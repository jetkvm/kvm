package websecure

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"testing"
	"time"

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

func TestCertificateFromAClockBehindTheBuildIsValidFromTheBuild(t *testing.T) {
	logger := zerolog.Nop()
	signer := NewSelfSigner(NewCertStore(t.TempDir(), &logger), &logger, "jetkvm.local", "JetKVM", "Test", "JetKVM Test CA")
	built := time.Now().AddDate(20, 0, 0).UTC().Truncate(time.Second)
	signer.EarliestIssue = built

	served, err := signer.GetCertificate(&tls.ClientHelloInfo{ServerName: "kvm.example.lan"})
	if err != nil || served == nil {
		t.Fatalf("no certificate: %v", err)
	}
	roots := x509.NewCertPool()
	ca, err := x509.ParseCertificate(served.Certificate[1])
	if err != nil {
		t.Fatal(err)
	}
	roots.AddCert(ca)
	leaf, err := x509.ParseCertificate(served.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []int{0, 300} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: "kvm.example.lan", CurrentTime: built.AddDate(0, 0, day)}); err != nil {
			t.Errorf("%d days after the build: %v", day, err)
		}
	}
}
