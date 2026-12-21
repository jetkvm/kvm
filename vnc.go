package kvm

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jetkvm/kvm/internal/keyboard"
	"github.com/jetkvm/kvm/internal/logging"
	"github.com/jetkvm/kvm/internal/native"
	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/jetkvm/kvm/internal/vnc"
	"golang.org/x/crypto/bcrypt"
)

const (
	vncPasswordMaxLength = 8
	videoCodecH264       = native.VideoCodecH264

	vncLEDScrollLock = 0x01
	vncLEDNumLock    = 0x02
	vncLEDCapsLock   = 0x04
)

var (
	vncLogger = logging.GetSubsystemLogger("vnc")

	vncMu       sync.Mutex
	vncServer   atomic.Pointer[vnc.Server]
	vncListener net.Listener
	vncError    atomic.Pointer[string]

	vncPort = 5900

	vncVideoHeld     atomic.Bool
	nativeVideoCodec atomic.Int32
	vncScreenMu      sync.Mutex

	errVNCNeedsPassword = errors.New("set a device password or a VNC password first")
	errVNCPasswordForm  = fmt.Errorf("the VNC password must have 1 to %d printable ASCII characters", vncPasswordMaxLength)
)

type VNCState struct {
	Enabled        bool             `json:"enabled"`
	Port           int              `json:"port"`
	DevicePassword bool             `json:"devicePassword"`
	VNCPassword    bool             `json:"vncPassword"`
	MaxViewers     int              `json:"maxViewers"`
	Viewers        []vnc.ClientInfo `json:"viewers"`
	Error          string           `json:"error,omitempty"`
}

type vncAuth struct{}

func (vncAuth) Locked(ip string) bool {
	allowed, _ := passwordRateLimiter.IsAllowed(ip)
	return !allowed
}

func (vncAuth) HasPassword() bool { return config.HashedPassword != "" }

func (vncAuth) CheckPassword(password string) bool {
	hashed := config.HashedPassword
	return hashed != "" && bcrypt.CompareHashAndPassword([]byte(hashed), []byte(password)) == nil
}

func (vncAuth) VNCPassword() string { return config.VNCPassword }

func (vncAuth) Record(ip string, ok bool) {
	if ok {
		passwordRateLimiter.RecordSuccess(ip)
	} else {
		passwordRateLimiter.RecordFailure(ip)
	}
}

type vncVideo struct{}

func (vncVideo) Hold() {
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()
	vncVideoHeld.Store(true)
	stopVideoSleepModeTicker()
	_ = applyHostDisplayAdvertisement("vnc_viewer")
	if getActiveSessions() == 0 || videoPausedBy != nil {
		startVNCVideoLocked()
	}
}

func (vncVideo) Release() {
	vncVideoHeld.Store(false)
	screenshotMu.Lock()
	screenshot := !screenshotUntil.IsZero()
	screenshotMu.Unlock()
	if screenshot || !stopVideoUnlessBrowserWatches() {
		return
	}
	if getActiveSessions() == 0 {
		_ = applyHostDisplayAdvertisement("vnc_viewers_gone")
		startVideoSleepModeTicker()
	}
}

func (vncVideo) SetJPEGStream(enabled bool, fps, quality int) error {
	return nativeInstance.VideoSetJPEGStream(native.JPEGStream{Enabled: enabled, FPS: fps, Quality: quality})
}

func (vncVideo) RequestKeyframe() {
	if !osServicesOwnsVideo() {
		hardwareKeyframes.request()
	}
}

type vncInput struct{}

func (vncInput) Keyboard(modifier byte, keys []byte) {
	recordHumanInput()
	_ = rpcKeyboardReport(modifier, keys)
}

func (vncInput) Pointer(x, y int, buttons byte) {
	recordHumanMouseReport(buttons)
	_ = rpcAbsMouseReport(x, y, buttons)
}

func (vncInput) Wheel(vertical, horizontal int8) {
	recordHumanInput()
	_ = rpcWheelReport(vertical, horizontal)
}

func (vncInput) Layout() *keyboard.Layout {
	layout, err := currentKeyboardLayout()
	if err != nil {
		return nil
	}
	return layout
}

func startVNCVideoLocked() {
	if osServicesOwnsVideo() || (videoPausedBy != nil && !videoPauseForHiddenTab) {
		return
	}
	setNativeVideoCodecLocked(videoCodecH264)
	_ = nativeInstance.VideoStart()
}

func setNativeVideoCodecLocked(codec int) {
	if int(nativeVideoCodec.Load()) != codec {
		if vncVideoHeld.Load() {
			_ = nativeInstance.VideoStop()
		}
		if server := vncServer.Load(); server != nil {
			server.RestartVideo()
		}
	}
	_ = nativeInstance.VideoSetCodecType(codec)
	nativeVideoCodec.Store(int32(codec))
	go vncScreenChanged()
}

func vncServerName(name string, own []string) string {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	if name == "" {
		return ""
	}
	for _, known := range own {
		if strings.EqualFold(strings.TrimSuffix(known, "."), name) {
			return name
		}
	}
	return ""
}

func vncCertificate(info *tls.ClientHelloInfo) (*tls.Certificate, error) {
	switch config.TLSMode {
	case "custom":
		if cert := certStore.GetCertificate(webSecureCustomCertificateName); cert != nil {
			return cert, nil
		}
	case tlsModeTailscale:
		if cert := tailscaleCert.certificateFor(info.ServerName); cert != nil {
			return cert, nil
		}
	}
	known := *info
	known.ServerName = vncServerName(info.ServerName, ownHostNames())
	return selfSignedCertificate(&known)
}

func vncScreen() vnc.Screen {
	state := lastVideoState
	if osServicesOwnsVideo() || !state.Ready || state.Error != "" {
		return vnc.Screen{}
	}
	return vnc.Screen{
		Width:  state.Width,
		Height: state.Height,
		Signal: true,
		H264:   nativeVideoCodec.Load() == videoCodecH264,
	}
}

func vncScreenChanged() {
	vncScreenMu.Lock()
	defer vncScreenMu.Unlock()
	if server := vncServer.Load(); server != nil {
		server.SetScreen(vncScreen())
	}
}

func keyboardStateChanged(state usbgadget.KeyboardState) {
	vncLEDsChanged(state)
	if session := currentSession; session != nil {
		session.reportHidRPCKeyboardLedState(state)
	}
}

func vncLEDsChanged(state usbgadget.KeyboardState) {
	server := vncServer.Load()
	if server == nil {
		return
	}
	var leds byte
	if state.ScrollLock {
		leds |= vncLEDScrollLock
	}
	if state.NumLock {
		leds |= vncLEDNumLock
	}
	if state.CapsLock {
		leds |= vncLEDCapsLock
	}
	server.SetLEDs(leds)
}

func vncPushVideo(frame []byte, codec int) {
	if server := vncServer.Load(); server != nil && codec == videoCodecH264 {
		server.PushH264(frame)
	}
}

func vncPushVideoFrame(frame *native.FrameBuffer, codec int) {
	if server := vncServer.Load(); server != nil && codec == videoCodecH264 {
		server.PushH264Frame(frame)
	}
}

func vncViewers() int {
	if server := vncServer.Load(); server != nil {
		return len(server.Clients())
	}
	return 0
}

func vncNativeRestarted() {
	if server := vncServer.Load(); server != nil {
		server.Refresh()
	}
}

var vncCoexistenceLock sync.Mutex

// vncSyncCoexistence tells the VNC server if a web session shares the device.
// Each report reads the session count and the server under its own lock, so
// the last report to finish gives the newest count to the server that runs
// then. The report can wait for the native process, so it does not hold vncMu.
func vncSyncCoexistence() {
	if vncServer.Load() == nil {
		return
	}
	go func() {
		vncCoexistenceLock.Lock()
		defer vncCoexistenceLock.Unlock()
		if server := vncServer.Load(); server != nil {
			server.SetCoexistence(getActiveSessions() > 0)
		}
	}()
}

func currentVNCState() VNCState {
	state := VNCState{
		Enabled:        config.VNCEnabled,
		Port:           vncPort,
		DevicePassword: config.HashedPassword != "",
		VNCPassword:    config.VNCPassword != "",
		MaxViewers:     vnc.MaxClients,
		Viewers:        []vnc.ClientInfo{},
		Error:          vncStartError(),
	}
	if server := vncServer.Load(); server != nil {
		state.Viewers = server.Clients()
	}
	return state
}

func vncStartError() string {
	if message := vncError.Load(); message != nil {
		return *message
	}
	return ""
}

func broadcastVNCState() {
	if session := currentSession; session != nil {
		writeJSONRPCEvent("vncState", currentVNCState(), session)
	}
}

func startVNCLocked() error {
	if vncListener != nil {
		return nil
	}
	ensureCertStore()
	listen := net.ListenConfig{KeepAliveConfig: net.KeepAliveConfig{
		Enable:   true,
		Idle:     2 * time.Second,
		Interval: time.Second,
		Count:    3,
	}}
	listener, err := listen.Listen(context.Background(), "tcp", getBindAddress(vncPort))
	if err != nil {
		message := err.Error()
		vncError.Store(&message)
		return err
	}
	vncError.Store(nil)
	vncListener = &gatedListener{Listener: listener, gate: webGate}
	server := vnc.New(vnc.Options{
		Name:    func() string { return "JetKVM (" + GetDeviceID() + ")" },
		Auth:    vncAuth{},
		TLS:     &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: vncCertificate},
		Video:   vncVideo{},
		Input:   vncInput{},
		Changed: broadcastVNCState,
		Logger:  vncLogger,
	})
	// The server has the web session state before a viewer can connect. A
	// session that starts or ends from here on sends its own report, and the
	// report below covers one that changed during these lines.
	server.SetCoexistence(getActiveSessions() > 0)
	vncServer.Store(server)
	vncSyncCoexistence()
	// The screen is set under the screen lock, so that a video state change
	// during these lines cannot be overwritten by an older state.
	vncScreenChanged()
	if gadget != nil {
		gadget.WithKeyboardState(vncLEDsChanged)
	}
	go func(listener net.Listener) {
		if err := server.Serve(listener); !errors.Is(err, net.ErrClosed) {
			vncLogger.Warn().Err(err).Msg("VNC listener stopped")
		}
	}(vncListener)
	vncLogger.Info().Int("port", vncPort).Msg("VNC server started")
	return nil
}

func stopVNCLocked() {
	if vncListener == nil {
		return
	}
	_ = vncListener.Close()
	vncListener = nil
	if server := vncServer.Swap(nil); server != nil {
		server.Close()
	}
	vncLogger.Info().Msg("VNC server stopped")
}

func initVNC() {
	if !config.VNCEnabled {
		return
	}
	vncMu.Lock()
	defer vncMu.Unlock()
	if err := startVNCLocked(); err != nil {
		vncLogger.Warn().Err(err).Msg("failed to start the VNC server")
	}
}

func vncDevicePasswordChanged() {
	vncMu.Lock()
	if config.HashedPassword == "" && config.VNCPassword == "" && config.VNCEnabled {
		config.VNCEnabled = false
		stopVNCLocked()
	}
	if server := vncServer.Load(); server != nil {
		server.Disconnect(true)
	}
	vncMu.Unlock()
	broadcastVNCState()
}

func rpcGetVNCState() VNCState {
	vncMu.Lock()
	defer vncMu.Unlock()
	return currentVNCState()
}

func rpcSetVNCEnabled(enabled bool) (VNCState, error) {
	vncMu.Lock()
	defer vncMu.Unlock()
	if enabled && config.HashedPassword == "" && config.VNCPassword == "" {
		return currentVNCState(), errVNCNeedsPassword
	}
	if enabled != config.VNCEnabled {
		config.VNCEnabled = enabled
		if err := SaveConfig(); err != nil {
			config.VNCEnabled = !enabled
			return currentVNCState(), fmt.Errorf("failed to save the VNC setting: %w", err)
		}
	}
	if !enabled {
		stopVNCLocked()
		return currentVNCState(), nil
	}
	err := startVNCLocked()
	return currentVNCState(), err
}

func rpcSetVNCPassword(password string) (VNCState, error) {
	vncMu.Lock()
	defer vncMu.Unlock()
	if len(password) > vncPasswordMaxLength {
		return currentVNCState(), errVNCPasswordForm
	}
	for _, char := range []byte(password) {
		if char < 0x20 || char > 0x7e {
			return currentVNCState(), errVNCPasswordForm
		}
	}
	previousPassword, previousEnabled := config.VNCPassword, config.VNCEnabled
	config.VNCPassword = password
	if password == "" && config.HashedPassword == "" {
		config.VNCEnabled = false
	}
	if err := SaveConfig(); err != nil {
		config.VNCPassword, config.VNCEnabled = previousPassword, previousEnabled
		return currentVNCState(), fmt.Errorf("failed to save the VNC password: %w", err)
	}
	if !config.VNCEnabled {
		stopVNCLocked()
	}
	if server := vncServer.Load(); server != nil && password != previousPassword {
		server.Disconnect(false)
	}
	return currentVNCState(), nil
}
