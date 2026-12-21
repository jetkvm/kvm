package websecure

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"testing"

	"github.com/rs/zerolog"
)

type localAddrConn struct {
	net.Conn
	local net.Addr
}

func (c localAddrConn) LocalAddr() net.Addr  { return c.local }
func (c localAddrConn) RemoteAddr() net.Addr { return c.local }

func TestCertificateWithoutServerNameCoversTheLocalAddress(t *testing.T) {
	logger := zerolog.Nop()
	signer := NewSelfSigner(NewCertStore(t.TempDir(), &logger), &logger, "jetkvm.local", "JetKVM", "Test", "JetKVM Test CA")

	for _, address := range []net.TCPAddr{
		{IP: net.ParseIP("192.168.1.50"), Port: 5900},
		{IP: net.ParseIP("fd00::1234"), Port: 5900},
		{IP: net.ParseIP("fe80::1"), Port: 443, Zone: "eth0"},
	} {
		cert, err := signer.GetCertificate(&tls.ClientHelloInfo{Conn: localAddrConn{local: &address}})
		if err != nil || cert == nil {
			t.Fatalf("no certificate for %v: %v", &address, err)
		}
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		if len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(address.IP) {
			t.Errorf("certificate for %v has IP addresses %v", &address, leaf.IPAddresses)
		}
	}
}
