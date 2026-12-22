package kvm

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"

	"github.com/jetkvm/kvm/internal/sync"
	"github.com/jetkvm/kvm/internal/websecure"
)

const (
	tlsStorePath                     = "/userdata/jetkvm/tls"
	webSecureSelfSignedDefaultDomain = "jetkvm.local"
	webSecureSelfSignedCAName        = "JetKVM Self-Signed CA"
	webSecureSelfSignedOrganization  = "JetKVM"
	webSecureSelfSignedOU            = "JetKVM Self-Signed"
	webSecureCustomCertificateName   = "user-defined"
)

var (
	certStore  *websecure.CertStore
	certSigner *websecure.SelfSigner
)

type TLSState struct {
	Mode        string              `json:"mode"`
	Certificate string              `json:"certificate"`
	PrivateKey  string              `json:"privateKey"`
	Tailscale   *TailscaleCertState `json:"tailscale,omitempty"`
}

var certStoreSetup sync.Mutex

func ensureCertStore() {
	certStoreSetup.Lock()
	defer certStoreSetup.Unlock()
	if certStore == nil {
		initCertStore()
	}
}

func initCertStore() {
	if certStore != nil {
		websecureLogger.Warn().Msg("TLS store already initialized, it should not be initialized again")
		return
	}
	store := websecure.NewCertStore(tlsStorePath, websecureLogger)
	store.LoadCertificates()

	certSigner = websecure.NewSelfSigner(
		store,
		websecureLogger,
		webSecureSelfSignedDefaultDomain,
		webSecureSelfSignedOrganization,
		webSecureSelfSignedOU,
		webSecureSelfSignedCAName,
	)
	certStore = store
}

func getCertificate(info *tls.ClientHelloInfo) (*tls.Certificate, error) {
	switch config.TLSMode {
	case "self-signed":
		return selfSignedCertificate(info)
	case "custom":
		return certStore.GetCertificate(webSecureCustomCertificateName), nil
	case tlsModeTailscale:
		if cert := tailscaleCert.certificateFor(info.ServerName); cert != nil {
			return cert, nil
		}
		return selfSignedCertificate(info)
	}

	websecureLogger.Info().Msg("TLS mode is disabled but WebSecure is running, returning nil")
	return nil, nil
}

func selfSignedCertificate(info *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if !certSigner.HasCertificate(info) && (isTimeSyncNeeded() || !timeSync.IsSyncSuccess()) {
		return nil, fmt.Errorf("time is not synced")
	}
	return certSigner.GetCertificate(info)
}

func getTLSState() TLSState {
	s := TLSState{Mode: "disabled"}
	switch config.TLSMode {
	case "custom":
		s.Mode = "custom"
		cert := certStore.GetCertificate(webSecureCustomCertificateName)
		if cert != nil {
			var certPEM []byte
			// convert to pem format
			for _, c := range cert.Certificate {
				block := pem.Block{
					Type:  "CERTIFICATE",
					Bytes: c,
				}

				certPEM = append(certPEM, pem.EncodeToMemory(&block)...)
			}
			s.Certificate = string(certPEM)
		}
	case "self-signed":
		s.Mode = "self-signed"
	case tlsModeTailscale:
		s.Mode = tlsModeTailscale
		s.Tailscale = tailscaleCert.snapshot()
	}

	return s
}

func setTLSState(s TLSState) error {
	tlsStateLock.Lock()
	defer tlsStateLock.Unlock()

	var isChanged = false

	switch s.Mode {
	case "disabled":
		if config.TLSMode != "" {
			isChanged = true
		}
		config.TLSMode = ""
	case "custom":
		if config.TLSMode == "" {
			isChanged = true
		}
		// parse pem to cert and key
		ensureCertStore()
		err, _ := certStore.ValidateAndSaveCertificate(webSecureCustomCertificateName, s.Certificate, s.PrivateKey, true)
		// warn doesn't matter as ... we don't know the hostname yet
		if err != nil {
			return fmt.Errorf("failed to save certificate: %w", err)
		}
		config.TLSMode = "custom"
	case "self-signed":
		if config.TLSMode == "" {
			isChanged = true
		}
		config.TLSMode = "self-signed"
	case tlsModeTailscale:
		if config.TLSMode == "" {
			isChanged = true
		}
		config.TLSMode = tlsModeTailscale
		tailscaleCert.ensure(true)
	default:
		return fmt.Errorf("invalid TLS mode: %s", s.Mode)
	}

	if !isChanged {
		websecureLogger.Info().Msg("TLS enabled state is not changed, not starting/stopping websecure server")
		return nil
	}

	if config.TLSMode == "" {
		websecureLogger.Info().Msg("Stopping websecure server, as TLS mode is disabled")
		stopWebSecureServer()
	} else {
		websecureLogger.Info().Msg("Starting websecure server, as TLS mode is enabled")
		startWebSecureServer()
	}

	// The advertised Bonjour port follows TLS state (443 when on,
	// 80 when off), so refresh the mDNS service when it flips.
	restartMdns()

	return nil
}

var (
	startTLS       = make(chan chan struct{})
	stopTLS        = make(chan struct{})
	tlsServiceLock = sync.Mutex{}
	tlsStateLock   = sync.Mutex{}
	tlsStarted     = false
)

// RunWebSecureServer runs a web server with TLS.
func runWebSecureServer(listening chan<- struct{}) {
	tlsServiceLock.Lock()
	defer tlsServiceLock.Unlock()

	tlsStarted = true
	defer func() {
		tlsStarted = false
	}()

	r := setupRouter()

	// Determine the binding address based on the config
	bindAddress := getBindAddress(443)

	server := &http.Server{
		Handler:           r,
		ReadHeaderTimeout: webReadHeaderTimeout,
		TLSConfig: &tls.Config{
			MaxVersion:       tls.VersionTLS13,
			CurvePreferences: []tls.CurveID{},
			GetCertificate:   getCertificate,
		},
	}
	websecureLogger.Info().Str("bindAddress", bindAddress).Bool("loopbackOnly", config.LocalLoopbackOnly).Msg("Starting websecure server")

	go func() {
		<-stopTLS
		websecureLogger.Info().Msg("Shutting down websecure server")
		err := server.Shutdown(context.Background())
		if err != nil {
			websecureLogger.Error().Err(err).Msg("failed to shutdown websecure server")
		}
	}()

	ln, err := listenWeb(bindAddress)
	if err != nil {
		panic(err)
	}
	close(listening)

	err = server.ServeTLS(ln, "", "")
	if !errors.Is(err, http.ErrServerClosed) {
		panic(err)
	}
}

func stopWebSecureServer() {
	if !tlsStarted {
		websecureLogger.Info().Msg("Websecure server is not running, not stopping it")
		return
	}
	stopTLS <- struct{}{}
}

func startWebSecureServer() {
	if tlsStarted {
		websecureLogger.Info().Msg("Websecure server is already running, not starting it again")
		return
	}
	listening := make(chan struct{})
	startTLS <- listening
	<-listening
}

func RunWebSecureServer() {
	for listening := range startTLS {
		websecureLogger.Info().Msg("Starting websecure server, as we have received a start signal")
		ensureCertStore()
		go runWebSecureServer(listening)
	}
}
