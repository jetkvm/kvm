package kvm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hirochachacha/go-smb2"

	"github.com/jetkvm/kvm/internal/sync"
)

// Network virtual media: an image on an SMB share, read by the app and
// served to the host through the NBD device like a URL mount. No kernel SMB
// support is needed. go-smb2 speaks SMB 2.0.2 to 3.1.1; SMB 1 is not supported.

type NetworkMediaSettings struct {
	Protocol string `json:"protocol"` // a key of smbDialects
	Server   string `json:"server"`
	Share    string `json:"share"`
	Path     string `json:"path"`
	Username string `json:"username"`
	Password string `json:"password"`
	Domain   string `json:"domain"`
}

const (
	networkMediaPasswordMask = "********"
	networkMediaTimeout      = 15 * time.Second // one SMB call, under the host's 30 s SCSI timeout
	networkMediaRetryFor     = 25 * time.Second // a failed read ends the NBD export, so keep trying
	networkMediaSavedMax     = 10
	minCDROMImageSize        = 300 * 2048 // the kernel refuses a smaller CD-ROM (errno 525)
)

// smbDialects pins the SMB version; auto offers 3.1.1 down to 2.0.2 and takes
// the highest the server knows. go-smb2 offers a pinned dialect alone, so smb3
// is 3.1.1 only and smb2 is 2.1 only.
var smbDialects = map[string]uint16{"auto": 0, "smb3": 0x311, "smb2": 0x210}

// savedNetworkMediaMu guards config.SavedNetworkMedia; RPCs run concurrently.
var savedNetworkMediaMu sync.Mutex

var (
	errNetworkMediaPassword = errors.New("enter the password again: the saved one is for another share or user")
	errNetworkMediaLogin    = errors.New("login refused")
)

func (s *NetworkMediaSettings) normalize() error {
	if s.Protocol == "" {
		s.Protocol = "auto"
	}
	if _, ok := smbDialects[s.Protocol]; !ok {
		return fmt.Errorf("unknown protocol %q: use auto, smb3 or smb2", s.Protocol)
	}
	s.Server = strings.Trim(strings.TrimSpace(s.Server), `/\`)
	s.Share = strings.Trim(strings.TrimSpace(s.Share), `/\`)
	s.Path = strings.Trim(strings.ReplaceAll(strings.TrimSpace(s.Path), "/", `\`), `\`)
	for strings.Contains(s.Path, `\\`) {
		s.Path = strings.ReplaceAll(s.Path, `\\`, `\`)
	}
	s.Username = strings.TrimSpace(s.Username)
	s.Domain = strings.TrimSpace(s.Domain)
	switch {
	case s.Server == "" || strings.ContainsAny(s.Server, `/\`):
		return errors.New("enter the server name or address")
	case s.Share == "" || strings.ContainsAny(s.Share, `/\`):
		return errors.New("enter the share name")
	}
	for _, part := range strings.Split(s.Path, `\`) {
		if strings.TrimSpace(part) == ".." {
			return errors.New("the image path cannot leave the share")
		}
	}
	return nil
}

// location names the image the way Windows does: \\server\share\path. It
// keys the saved images.
func (s *NetworkMediaSettings) location() string {
	return `\\` + s.Server + `\` + s.Share + `\` + s.Path
}

// displayURL names the image without the login, for the UI and MQTT.
func (s *NetworkMediaSettings) displayURL() string {
	return "smb://" + s.Server + "/" + s.Share + "/" + strings.ReplaceAll(s.Path, `\`, "/")
}

// resolveNetworkMediaPassword swaps the mask the UI shows for the saved
// password, only for the server and login it was saved for: another path or
// share on that server may use it, another server may not. An API token below
// Admin may only use a saved password for the very image it was saved for,
// since saving is for Admins.
func resolveNetworkMediaPassword(token *APIToken, s *NetworkMediaSettings) error {
	savedNetworkMediaMu.Lock()
	defer savedNetworkMediaMu.Unlock()
	return resolveNetworkMediaPasswordHeld(token, s)
}

// resolveNetworkMediaPasswordHeld is resolveNetworkMediaPassword for a caller
// that holds savedNetworkMediaMu.
func resolveNetworkMediaPasswordHeld(token *APIToken, s *NetworkMediaSettings) error {
	if s.Password != networkMediaPasswordMask {
		return nil
	}
	sameLogin := func(saved NetworkMediaSettings) bool {
		return saved.Server == s.Server && saved.Username == s.Username && saved.Domain == s.Domain
	}
	// The entry for this very image first, then any with the same login.
	i := slices.IndexFunc(config.SavedNetworkMedia, func(saved NetworkMediaSettings) bool {
		return sameLogin(saved) && saved.location() == s.location()
	})
	if i < 0 && (token == nil || token.Role.allows(APIRoleAdmin)) {
		i = slices.IndexFunc(config.SavedNetworkMedia, sameLogin)
	}
	if i < 0 {
		return errNetworkMediaPassword
	}
	s.Password = config.SavedNetworkMedia[i].Password
	return nil
}

// networkImage reads the image file. A failed read reconnects until
// networkMediaRetryFor has passed, so a server restart does not end the mount.
// go-nbd sends one request at a time, so reads never run concurrently.
type networkImage struct {
	s    NetworkMediaSettings
	size int64
	mod  time.Time // with size, tells a reconnect it found the same file

	mu     sync.Mutex // guards conn and file, so Close can break a read in flight
	conn   net.Conn
	file   *smb2.File
	closed atomic.Bool
}

// guard closes the connection, failing the call in flight, if it takes longer
// than d: go-smb2 has no per-call timeout.
func guard(conn net.Conn, d time.Duration) func() bool {
	return time.AfterFunc(d, func() { _ = conn.Close() }).Stop
}

// openShare logs in and opens the share by deadline. track sees the
// connection before the login, so a Close can break it; false gives up.
func openShare(s NetworkMediaSettings, deadline time.Time, track func(net.Conn) bool) (net.Conn, *smb2.Share, error) {
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	addr := s.Server
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(strings.Trim(addr, "[]"), "445")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot reach %s: %w", s.Server, err)
	}
	if !track(conn) {
		_ = conn.Close()
		return nil, nil, os.ErrClosed
	}

	user := s.Username
	if user == "" {
		user = "guest" // go-smb2 cannot log in anonymously
	}
	d := &smb2.Dialer{
		Negotiator: smb2.Negotiator{SpecifiedDialect: smbDialects[s.Protocol]},
		Initiator:  &smb2.NTLMInitiator{User: user, Password: s.Password, Domain: s.Domain},
	}
	session, err := d.DialContext(ctx, conn)
	if err != nil {
		_ = conn.Close()
		var refused *smb2.ResponseError
		if errors.As(err, &refused) || errors.Is(err, os.ErrPermission) {
			return nil, nil, fmt.Errorf("cannot log in to %s: %w: %w", s.Server, errNetworkMediaLogin, err)
		}
		return nil, nil, fmt.Errorf("cannot connect to %s: %w", s.Server, err)
	}

	stop := guard(conn, time.Until(deadline))
	share, err := session.Mount(s.Share)
	stop()
	if err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("cannot open share %s: %w", s.Share, err)
	}
	return conn, share, nil
}

// connect opens the image by deadline and returns its size and time.
func (img *networkImage) connect(deadline time.Time) (os.FileInfo, error) {
	conn, share, err := openShare(img.s, deadline, func(conn net.Conn) bool {
		img.mu.Lock()
		img.conn = conn
		img.mu.Unlock()
		return !img.closed.Load()
	})
	if err != nil {
		img.disconnect()
		return nil, err
	}

	stop := guard(conn, time.Until(deadline))
	var info os.FileInfo
	file, err := share.Open(img.s.Path)
	if err == nil {
		info, err = file.Stat()
	}
	stop()
	if err == nil && info.IsDir() {
		err = errors.New("it is a folder, not an image file")
	}
	if err != nil {
		img.disconnect()
		return nil, fmt.Errorf("cannot open %s: %w", img.s.displayURL(), err)
	}

	img.mu.Lock()
	defer img.mu.Unlock()
	if img.conn != conn { // closed meanwhile
		return nil, os.ErrClosed
	}
	img.file = file
	return info, nil
}

func (img *networkImage) disconnect() {
	img.mu.Lock()
	defer img.mu.Unlock()
	if img.conn != nil {
		_ = img.conn.Close() // fails any SMB call at once; no polite logoff
	}
	img.conn, img.file = nil, nil
}

func (img *networkImage) ReadAt(p []byte, off int64) (int, error) {
	deadline := time.Now().Add(networkMediaRetryFor)
	for {
		if img.closed.Load() {
			return 0, os.ErrClosed
		}
		left := min(time.Until(deadline), networkMediaTimeout)
		img.mu.Lock()
		conn, file := img.conn, img.file
		img.mu.Unlock()

		var err error
		if file == nil {
			var info os.FileInfo
			info, err = img.connect(time.Now().Add(left))
			switch {
			case err == nil && (info.Size() != img.size || !info.ModTime().Equal(img.mod)):
				img.disconnect()
				return 0, fmt.Errorf("%s changed on the share", img.s.displayURL())
			case err == nil:
				continue
			case errors.Is(err, errNetworkMediaLogin), errors.Is(err, os.ErrClosed):
				return 0, err // retrying a refused login only risks locking the account
			}
		} else {
			stop := guard(conn, left)
			n, readErr := file.ReadAt(p, off)
			stop()
			if readErr == nil && n < len(p) {
				readErr = io.ErrUnexpectedEOF // go-nbd would send the short block as whole
			}
			if readErr == nil || errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
				return n, readErr
			}
			err = readErr
			img.disconnect()
		}

		if time.Until(deadline) < time.Second {
			nbdLogger.Error().Err(err).Str("image", img.s.displayURL()).Msg("network image read failed")
			return 0, err
		}
		nbdLogger.Warn().Err(err).Str("image", img.s.displayURL()).Msg("network image read failed, reconnecting")
		time.Sleep(time.Second)
	}
}

func (img *networkImage) Close() {
	img.closed.Store(true)
	img.disconnect()
}

// networkImageReader is set and cleared under virtualMediaStateMutex.
var networkImageReader *networkImage

func prepareNetworkMount(token *APIToken, s NetworkMediaSettings, mode VirtualMediaMode) (*networkImage, error) {
	if err := s.normalize(); err != nil {
		return nil, err
	}
	if s.Path == "" {
		return nil, errors.New("enter the path to the image file on the share")
	}
	if err := resolveNetworkMediaPassword(token, &s); err != nil {
		return nil, err
	}

	virtualMediaStateMutex.RLock()
	alreadyMounted := currentVirtualMediaState != nil
	virtualMediaStateMutex.RUnlock()
	if alreadyMounted {
		return nil, fmt.Errorf("another virtual media is already mounted")
	}

	img := &networkImage{s: s}
	var size int64
	info, err := img.connect(time.Now().Add(networkMediaTimeout))
	if err == nil {
		size, img.mod = info.Size(), info.ModTime()
	}
	switch {
	case err != nil:
	case size <= 0:
		err = errors.New("the image file is empty")
	case mode == CDROM && size < minCDROMImageSize:
		err = errors.New("a CD/DVD image must be at least 600 KB (300 sectors); mount a smaller image as a Disk")
	}
	if err != nil {
		img.Close()
		return nil, err
	}
	img.size = size

	virtualMediaStateMutex.Lock()
	defer virtualMediaStateMutex.Unlock()
	if currentVirtualMediaState != nil {
		img.Close()
		return nil, fmt.Errorf("another virtual media is already mounted")
	}
	logger.Info().Str("image", s.displayURL()).Int64("size", size).Msg("using network image")

	// As in prepareHTTPMount: eject before changing the mode.
	if err := ejectMassStorageImage(); err != nil {
		img.Close()
		return nil, fmt.Errorf("failed to eject before setting mass storage mode: %w", err)
	}
	if err := setMassStorageMode(mode == CDROM); err != nil {
		img.Close()
		return nil, fmt.Errorf("failed to set mass storage mode: %w", err)
	}

	networkImageReader = img
	currentVirtualMediaState = &VirtualMediaState{
		Source:   Network,
		Mode:     mode,
		URL:      s.displayURL(),
		Filename: path.Base(strings.ReplaceAll(s.Path, `\`, "/")),
		Size:     size,
	}
	return img, nil
}

var errNetworkMediaUnmounted = errors.New("the network image was unmounted while it was being mounted")

// ownsNetworkMount runs f under virtualMediaStateMutex while img is still the
// mounted image: an unmount, and a newer mount after it, may run meanwhile,
// and this mount must not touch the NBD device then. f must not read the
// image, since reads take the same lock.
func ownsNetworkMount(img *networkImage, f func() error) error {
	virtualMediaStateMutex.Lock()
	defer virtualMediaStateMutex.Unlock()
	if networkImageReader != img {
		return errNetworkMediaUnmounted
	}
	return f()
}

func rpcMountWithNetwork(token *APIToken, settings NetworkMediaSettings, mode VirtualMediaMode) error {
	img, err := prepareNetworkMount(token, settings, mode)
	if err != nil {
		return err
	}

	dev := NewNBDDevice()
	err = ownsNetworkMount(img, func() error {
		nbdDevice = dev // an unmount from here on closes it
		return nil
	})
	if err == nil {
		err = dev.Start()
	}
	if err == nil {
		//TODO: replace by polling on block device having right size
		time.Sleep(1 * time.Second)
		err = ownsNetworkMount(img, func() error { return nil })
	}
	if err == nil {
		// Not under the lock: setting the medium makes the kernel read the
		// image, and those reads take the lock in remoteImageBackend.
		err = gadget.SetMassStorageImage(nbdDevicePath)
		// An unmount in between ejected the medium before this set it; take
		// it out again unless a newer mount has the USB disk by now.
		virtualMediaStateMutex.Lock()
		stale := networkImageReader != img
		if stale && err == nil && currentVirtualMediaState == nil {
			_ = ejectMassStorageImage()
		}
		virtualMediaStateMutex.Unlock()
		if stale {
			img.Close() // the unmount closed the NBD device
			return errNetworkMediaUnmounted
		}
	}
	if err != nil {
		logger.Warn().Err(err).Msg("failed to mount network image")
		// Undo only this mount, in the same hold of the lock as the check.
		if ownsNetworkMount(img, unmountImageHeld) != nil {
			img.Close() // already unmounted, which closed the NBD device too
		}
		return err
	}
	if mqttManager != nil {
		mqttManager.publishVirtualMediaState()
	}
	return nil
}

// NetworkMediaEntry is a folder or image file on the share, for the file picker.
type NetworkMediaEntry struct {
	Name   string `json:"name"`
	Folder bool   `json:"folder"`
	Size   int64  `json:"size"`
}

// rpcListNetworkMediaFolder lists the folders and .iso/.img files in
// settings.Path, or at the top of the share when it is empty.
func rpcListNetworkMediaFolder(token *APIToken, settings NetworkMediaSettings) ([]NetworkMediaEntry, error) {
	if err := settings.normalize(); err != nil {
		return nil, err
	}
	if err := resolveNetworkMediaPassword(token, &settings); err != nil {
		return nil, err
	}
	conn, share, err := openShare(settings, time.Now().Add(networkMediaTimeout), func(net.Conn) bool { return true })
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	stop := guard(conn, networkMediaTimeout)
	infos, err := share.ReadDir(settings.Path)
	stop()
	if err != nil {
		return nil, fmt.Errorf("cannot list %s: %w", settings.displayURL(), err)
	}
	entries := []NetworkMediaEntry{}
	for _, info := range infos {
		name := info.Name()
		ext := strings.ToLower(path.Ext(name))
		switch {
		case strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$"): // hidden and system folders
		case info.IsDir():
			entries = append(entries, NetworkMediaEntry{Name: name, Folder: true})
		case ext == ".iso" || ext == ".img":
			entries = append(entries, NetworkMediaEntry{Name: name, Size: info.Size()})
		}
	}
	slices.SortFunc(entries, func(a, b NetworkMediaEntry) int {
		if a.Folder && !b.Folder {
			return -1 // folders first
		}
		if b.Folder && !a.Folder {
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return entries, nil
}

// rpcGetNetworkMediaSettings returns the saved images and logins, newest
// first, with the passwords masked like the MQTT password.
func rpcGetNetworkMediaSettings() ([]NetworkMediaSettings, error) {
	savedNetworkMediaMu.Lock()
	defer savedNetworkMediaMu.Unlock()
	saved := make([]NetworkMediaSettings, 0, len(config.SavedNetworkMedia))
	for _, s := range config.SavedNetworkMedia {
		if s.Password != "" {
			s.Password = networkMediaPasswordMask
		}
		saved = append(saved, s)
	}
	return saved, nil
}

// rpcSetNetworkMediaSettings saves an image and its login at the top of the
// list, in place of an older entry for the same image.
func rpcSetNetworkMediaSettings(settings NetworkMediaSettings) error {
	if err := settings.normalize(); err != nil {
		return err
	}
	// The password is resolved under the same lock as the save, so a delete
	// in between cannot be undone by a login copied before it.
	savedNetworkMediaMu.Lock()
	if err := resolveNetworkMediaPasswordHeld(nil, &settings); err != nil {
		savedNetworkMediaMu.Unlock()
		return err
	}
	saved := []NetworkMediaSettings{settings}
	for _, s := range config.SavedNetworkMedia {
		if s.location() != settings.location() && len(saved) < networkMediaSavedMax {
			saved = append(saved, s)
		}
	}
	config.SavedNetworkMedia = saved
	savedNetworkMediaMu.Unlock()
	return SaveConfig()
}

// rpcDeleteNetworkMediaSettings deletes a saved image and its login, or all of
// them when location is empty. It needs no password, so a login that no
// longer works can still be deleted.
func rpcDeleteNetworkMediaSettings(location string) error {
	savedNetworkMediaMu.Lock()
	config.SavedNetworkMedia = slices.DeleteFunc(config.SavedNetworkMedia,
		func(s NetworkMediaSettings) bool { return location == "" || s.location() == location })
	savedNetworkMediaMu.Unlock()
	return SaveConfig()
}
