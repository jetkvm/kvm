package websecure

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"math/big"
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

func TestExpiredCertificateIsReplacedAndTheCAStays(t *testing.T) {
	logger := zerolog.Nop()
	storePath := t.TempDir()
	hello := &tls.ClientHelloInfo{ServerName: "kvm.example.lan"}
	serve := func(caName string) *tls.Certificate {
		t.Helper()
		store := NewCertStore(storePath, &logger)
		store.LoadCertificates()
		cert, err := NewSelfSigner(store, &logger, "jetkvm.local", "JetKVM", "Test", caName).GetCertificate(hello)
		if err != nil || cert == nil {
			t.Fatalf("no certificate: %v", err)
		}
		return cert
	}

	first := serve("JetKVM Test CA")
	if !bytes.Equal(serve("JetKVM Test CA").Certificate[0], first.Certificate[0]) {
		t.Fatal("a valid certificate was replaced")
	}

	ca, err := x509.ParseCertificate(first.Certificate[1])
	if err != nil {
		t.Fatal(err)
	}
	store := NewCertStore(storePath, &logger)
	store.LoadCertificates()
	caKey := store.GetCertificate(selfSignerCAMagicName).PrivateKey
	old := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		DNSNames:     []string{hello.ServerName},
		NotBefore:    time.Now().AddDate(-2, 0, 0),
		NotAfter:     time.Now().AddDate(-1, 0, 0),
	}
	key := first.PrivateKey.(*ecdsa.PrivateKey)
	der, err := x509.CreateCertificate(rand.Reader, old, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	store.certificates[hello.ServerName] = &tls.Certificate{Certificate: [][]byte{der, first.Certificate[1]}, PrivateKey: key}
	store.saveCertificate(hello.ServerName)

	if !bytes.Equal(serve("Another CA").Certificate[0], der) {
		t.Error("a certificate from another issuer was replaced")
	}
	renewed := serve("JetKVM Test CA")
	leaf, err := x509.ParseCertificate(renewed.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if time.Now().After(leaf.NotAfter) {
		t.Errorf("the expired certificate is still served, valid until %v", leaf.NotAfter)
	}
	if !bytes.Equal(renewed.Certificate[1], first.Certificate[1]) {
		t.Error("the CA changed")
	}
}

func TestSimultaneousConnectionsGetTheSameCertificate(t *testing.T) {
	logger := zerolog.Nop()
	signer := NewSelfSigner(NewCertStore(t.TempDir(), &logger), &logger, "jetkvm.local", "JetKVM", "Test", "JetKVM Test CA")
	for name := range 100 {
		hello := &tls.ClientHelloInfo{ServerName: fmt.Sprintf("kvm%d.example.lan", name)}
		served := make(chan *tls.Certificate)
		for range 8 {
			go func() {
				cert, _ := signer.GetCertificate(hello)
				served <- cert
			}()
		}
		first := <-served
		if first == nil {
			t.Fatal("no certificate")
		}
		for range 7 {
			if cert := <-served; cert == nil || !bytes.Equal(cert.Certificate[0], first.Certificate[0]) {
				t.Fatal("two connections got different certificates")
			}
		}
	}
}

func TestExpiredCAStays(t *testing.T) {
	logger := zerolog.Nop()
	store := NewCertStore(t.TempDir(), &logger)
	signer := NewSelfSigner(store, &logger, "jetkvm.local", "JetKVM", "Test", "JetKVM Test CA")
	key := signer.getCA().PrivateKey.(*ecdsa.PrivateKey)
	old := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               signer.caInfo,
		NotBefore:             time.Now().AddDate(-11, 0, 0),
		NotAfter:              time.Now().AddDate(-1, 0, 0),
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, old, old, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	store.certificates[selfSignerCAMagicName] = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}

	cert, err := signer.GetCertificate(&tls.ClientHelloInfo{ServerName: "kvm.example.lan"})
	if err != nil || cert == nil {
		t.Fatalf("no certificate: %v", err)
	}
	if !bytes.Equal(cert.Certificate[1], der) {
		t.Error("the CA was replaced")
	}
}
