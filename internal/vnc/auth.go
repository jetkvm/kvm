package vnc

import (
	"bufio"
	"crypto/des"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net"
	"time"
)

const (
	securityVNCAuth  = 2
	securityVeNCrypt = 19

	vencryptX509VNC   = 261
	vencryptX509Plain = 262

	maxCredentialBytes = 1024
)

var (
	errAuthFailed = errors.New("authentication failed")
	errLocked     = errors.New("too many failed attempts")
	errNoMethod   = errors.New("no authentication method is set up")
	errRefused    = errors.New("connection refused")
)

type Authenticator interface {
	Locked(ip string) bool
	HasPassword() bool
	CheckPassword(password string) bool
	VNCPassword() string
	Record(ip string, ok bool)
}

type handshake struct {
	conn    net.Conn
	rw      *bufio.ReadWriter
	minor   int
	auth    Authenticator
	tls     *tls.Config
	ip      string
	refusal error

	devicePassword bool
}

func vncAuthResponse(password string, challenge [16]byte) ([16]byte, error) {
	var key [8]byte
	copy(key[:], password)
	for i := range key {
		key[i] = bits.Reverse8(key[i])
	}
	var response [16]byte
	block, err := des.NewCipher(key[:])
	if err != nil {
		return response, err
	}
	block.Encrypt(response[:8], challenge[:8])
	block.Encrypt(response[8:], challenge[8:])
	return response, nil
}

func (h *handshake) run() (net.Conn, *bufio.ReadWriter, error) {
	if _, err := h.rw.WriteString("RFB 003.008\n"); err != nil {
		return nil, nil, err
	}
	if err := h.rw.Flush(); err != nil {
		return nil, nil, err
	}
	var version [12]byte
	if _, err := io.ReadFull(h.rw, version[:]); err != nil {
		return nil, nil, err
	}
	var major int
	if _, err := fmt.Sscanf(string(version[:]), "RFB %03d.%03d\n", &major, &h.minor); err != nil || major != 3 {
		return nil, nil, fmt.Errorf("unsupported protocol version %q", version[:])
	}
	_ = h.conn.SetDeadline(time.Now().Add(handshakeTimeout))

	err := h.authenticate()
	if err == nil {
		if h.devicePassword {
			h.auth.Record(h.ip, true)
		}
		return h.conn, h.rw, h.result(nil)
	}
	if errors.Is(err, errAuthFailed) {
		h.auth.Record(h.ip, false)
		_ = h.result(err)
	}
	if errors.Is(err, errLocked) {
		_ = h.result(err)
	}
	return nil, nil, err
}

func (h *handshake) result(failure error) error {
	if failure == nil {
		_ = binary.Write(h.rw, binary.BigEndian, uint32(0))
		return h.rw.Flush()
	}
	_ = binary.Write(h.rw, binary.BigEndian, uint32(1))
	if h.minor >= 8 {
		writeString(h.rw, failure.Error())
	}
	return h.rw.Flush()
}

func (h *handshake) refuse(reason error) error {
	if h.minor < 7 {
		_ = binary.Write(h.rw, binary.BigEndian, uint32(0))
	} else {
		_ = h.rw.WriteByte(0)
	}
	writeString(h.rw, reason.Error())
	_ = h.rw.Flush()
	return fmt.Errorf("%w: %s", errRefused, reason)
}

func (h *handshake) authenticate() error {
	if h.refusal != nil {
		return h.refuse(h.refusal)
	}
	if h.auth.Locked(h.ip) {
		return h.refuse(errLocked)
	}
	vncPassword := h.auth.VNCPassword()
	var types []byte
	if h.tls != nil && (h.auth.HasPassword() || vncPassword != "") {
		types = append(types, securityVeNCrypt)
	}
	if vncPassword != "" {
		types = append(types, securityVNCAuth)
	}
	if len(types) == 0 {
		return h.refuse(errNoMethod)
	}

	if h.minor < 7 {
		if vncPassword == "" {
			return h.refuse(errNoMethod)
		}
		if err := binary.Write(h.rw, binary.BigEndian, uint32(securityVNCAuth)); err != nil {
			return err
		}
		return h.vncAuth(vncPassword)
	}

	_ = h.rw.WriteByte(byte(len(types)))
	if _, err := h.rw.Write(types); err != nil {
		return err
	}
	if err := h.rw.Flush(); err != nil {
		return err
	}
	chosen, err := h.rw.ReadByte()
	if err != nil {
		return err
	}
	switch {
	case chosen == securityVNCAuth && vncPassword != "":
		return h.vncAuth(vncPassword)
	case chosen == securityVeNCrypt && types[0] == securityVeNCrypt:
		return h.vencrypt(vncPassword)
	}
	return fmt.Errorf("client chose security type %d, which was not offered", chosen)
}

func (h *handshake) vncAuth(password string) error {
	var challenge, response [16]byte
	if _, err := rand.Read(challenge[:]); err != nil {
		return err
	}
	if _, err := h.rw.Write(challenge[:]); err != nil {
		return err
	}
	if err := h.rw.Flush(); err != nil {
		return err
	}
	if _, err := io.ReadFull(h.rw, response[:]); err != nil {
		return err
	}
	expected, err := vncAuthResponse(password, challenge)
	if err != nil {
		return err
	}
	if h.auth.Locked(h.ip) {
		return errLocked
	}
	if subtle.ConstantTimeCompare(expected[:], response[:]) != 1 {
		return errAuthFailed
	}
	return nil
}

func (h *handshake) vencrypt(vncPassword string) error {
	if _, err := h.rw.Write([]byte{0, 2}); err != nil {
		return err
	}
	if err := h.rw.Flush(); err != nil {
		return err
	}
	var version [2]byte
	if _, err := io.ReadFull(h.rw, version[:]); err != nil {
		return err
	}
	if version != [2]byte{0, 2} {
		_ = h.rw.WriteByte(255)
		_ = h.rw.Flush()
		return fmt.Errorf("unsupported VeNCrypt version %d.%d", version[0], version[1])
	}

	var subtypes []uint32
	if h.auth.HasPassword() {
		subtypes = append(subtypes, vencryptX509Plain)
	}
	if vncPassword != "" {
		subtypes = append(subtypes, vencryptX509VNC)
	}
	_ = h.rw.WriteByte(0)
	_ = h.rw.WriteByte(byte(len(subtypes)))
	if err := binary.Write(h.rw, binary.BigEndian, subtypes); err != nil {
		return err
	}
	if err := h.rw.Flush(); err != nil {
		return err
	}
	var chosen uint32
	if err := binary.Read(h.rw, binary.BigEndian, &chosen); err != nil {
		return err
	}
	offered := false
	for _, subtype := range subtypes {
		offered = offered || subtype == chosen
	}
	if !offered {
		_ = h.rw.WriteByte(0)
		_ = h.rw.Flush()
		return fmt.Errorf("client chose VeNCrypt subtype %d, which was not offered", chosen)
	}
	_ = h.rw.WriteByte(1)
	if err := h.rw.Flush(); err != nil {
		return err
	}

	if h.rw.Reader.Buffered() > 0 {
		return errors.New("client sent data before the TLS handshake")
	}
	secure := tls.Server(h.conn, h.tls)
	if err := secure.Handshake(); err != nil {
		return err
	}
	h.conn = secure
	h.rw = bufio.NewReadWriter(bufio.NewReader(secure), bufio.NewWriterSize(secure, writeBufferBytes))

	if chosen == vencryptX509VNC {
		return h.vncAuth(vncPassword)
	}
	var lengths [2]uint32
	if err := binary.Read(h.rw, binary.BigEndian, &lengths); err != nil {
		return err
	}
	if lengths[0] > maxCredentialBytes || lengths[1] > maxCredentialBytes {
		return errAuthFailed
	}
	credentials := make([]byte, lengths[0]+lengths[1])
	if _, err := io.ReadFull(h.rw, credentials); err != nil {
		return err
	}
	if h.auth.Locked(h.ip) {
		return errLocked
	}
	if !h.auth.CheckPassword(string(credentials[lengths[0]:])) {
		return errAuthFailed
	}
	h.devicePassword = true
	return nil
}

func writeString(w io.Writer, text string) {
	_ = binary.Write(w, binary.BigEndian, uint32(len(text)))
	_, _ = io.WriteString(w, text)
}
