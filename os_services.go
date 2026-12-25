package kvm

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jetkvm/kvm/internal/logging"
	"github.com/jetkvm/kvm/internal/osservices"
	"github.com/jetkvm/kvm/internal/osservices/ffs"
	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/pion/webrtc/v4"
)

// IP-KVM OS Services: a service on the target computer talks to the KVM
// over the KVM's USB cable (jetkvm/os-services PROTOCOL.md). The protocol
// runs in internal/osservices; this file connects it to the USB gadget, the
// settings, the browser and the video pipeline.

var osServicesLogger = logging.GetSubsystemLogger("os_services")

const (
	osServicesUSBKey      = "os_services"
	osServicesFFSInstance = "os_services"
	osServicesFFSMount    = "/dev/ffs-os-services"
	osServicesKeyPath     = "/userdata/jetkvm/os_services.key"
	osServicesTick        = 50 * time.Millisecond
	// The RPC waits this long for a clipboard answer: the session's own
	// timeout, a write and some slack.
	osServicesClipboardWait = osservices.ClipboardTimeoutMS*time.Millisecond + 2500*time.Millisecond
)

var osServices *osServicesService

type clipboardResult struct {
	status    osservices.ClipboardStatus
	answered  bool
	text      string
	truncated bool
}

type osServicesService struct {
	link    *ffs.Link
	session *osservices.Session // guarded by link.Mu

	key         ed25519.PrivateKey
	fingerprint string
	start       time.Time

	fnMu sync.Mutex
	fn   *ffs.Function

	settingsMu       sync.Mutex
	settingsSequence uint32

	stateSignal chan struct{}
	// The source last logged; guarded by link.Mu.
	lastSource osservices.VideoSource
	// Read by the ticker only.
	hdmi hdmiSource

	// Guarded by link.Mu.
	clipboardWaits map[uint32]chan clipboardResult
	terminals      map[uint32]*guestTerminal
	drops          map[uint32]*guestDrop
	snapshotWaits  map[uint32]chan osservices.SnapshotImage
	treeWaits      map[uint32]chan osservices.AccessibilityTree

	// The session keeps one snapshot open; callers wait here for their turn.
	snapshotMu sync.Mutex

	video guestVideo
}

// initOSServices sets up OS Services before the USB gadget, which links the
// OS Services function once its descriptors are written.
func initOSServices() {
	if failsafeModeActive {
		return
	}
	key, err := loadOSServicesKey(osServicesKeyPath)
	if err != nil {
		osServicesLogger.Error().Err(err).Msg("OS Services disabled: no KVM key")
		return
	}
	digest := sha256.Sum256(key.Public().(ed25519.PublicKey))
	s := &osServicesService{
		key:            key,
		fingerprint:    osservices.FormatFingerprint(digest[:]),
		start:          time.Now(),
		stateSignal:    make(chan struct{}, 1),
		clipboardWaits: map[uint32]chan clipboardResult{},
		terminals:      map[uint32]*guestTerminal{},
		drops:          map[uint32]*guestDrop{},
		snapshotWaits:  map[uint32]chan osservices.SnapshotImage{},
		treeWaits:      map[uint32]chan osservices.AccessibilityTree{},
	}
	s.video.init(s)
	udc := ""
	if udcs, _ := filepath.Glob("/sys/class/udc/*"); len(udcs) > 0 {
		udc = filepath.Base(udcs[0])
	}
	s.link = ffs.NewLink(osServicesLogger, udc)
	s.session = osservices.New(s, s.config().sessionSettings(osservices.CodecH264))
	s.session.SetFingerprint(s.fingerprint)
	s.link.SetSession(s.session)
	osServices = s

	usbgadget.RegisterExternalFunction(usbgadget.ExternalFunction{
		Key:             osServicesUSBKey,
		Instance:        osServicesFFSInstance,
		Order:           5000,
		Prepare:         s.prepareFunction,
		Release:         s.releaseFunction,
		MSOSDescriptors: true,
		Enabled:         func() bool { return s.config().Enabled },
	})
	go s.ticker()
	go s.stateNotifier()
	osServicesLogger.Info().Str("fingerprint", s.fingerprint).Msg("OS Services ready")
}

// loadOSServicesKey reads the KVM's Ed25519 seed, or makes one. The key stays
// until a factory reset.
func loadOSServicesKey(path string) (ed25519.PrivateKey, error) {
	seed, err := os.ReadFile(path)
	if err == nil && len(seed) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(seed), nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	seed = make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, seed, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return nil, err
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// prepareFunction mounts the FunctionFS instance and writes its descriptors,
// unless the function is open; usbgadget calls it before each configuration.
func (s *osServicesService) prepareFunction(spareIN bool) error {
	s.fnMu.Lock()
	defer s.fnMu.Unlock()
	if s.fn != nil {
		return nil
	}
	if err := ffs.Mount(osServicesFFSMount, osServicesFFSInstance); err != nil {
		return err
	}
	fn, err := ffs.Open(osServicesFFSMount, spareIN)
	if err != nil {
		return err
	}
	s.fn = fn
	s.link.Start(fn)
	osServicesLogger.Info().Bool("spare_in", spareIN).Msg("OS Services USB function ready")
	return nil
}

// releaseFunction stops the link and closes the FunctionFS instance, so that
// the next prepareFunction writes the descriptors again. usbgadget calls it
// with the gadget detached from the USB controller. After an error the
// function stays open and the link stays stopped.
func (s *osServicesService) releaseFunction() error {
	s.fnMu.Lock()
	defer s.fnMu.Unlock()
	if s.fn == nil {
		return nil
	}
	if err := s.link.Stop(); err != nil {
		return err
	}
	s.fn.Close()
	s.fn = nil
	osServicesLogger.Info().Msg("OS Services USB function released")
	return nil
}

// osServicesNoteKVMRestart: the KVM restarts its own USB device; a session
// that ends for it does not count against the video retry budget.
func osServicesNoteKVMRestart() {
	if osServices != nil {
		osServices.link.NoteKVMRestart()
	}
}

func (s *osServicesService) config() OSServicesConfig {
	configLock.Lock()
	defer configLock.Unlock()
	if config == nil || config.OSServices == nil {
		return *defaultOSServicesConfig()
	}
	return *config.OSServices
}

// do runs fn with the session lock held.
func (s *osServicesService) do(fn func(*osservices.Session)) {
	s.link.Mu.Lock()
	defer s.link.Mu.Unlock()
	fn(s.session)
}

func (s *osServicesService) ticker() {
	t := time.NewTicker(osServicesTick)
	defer t.Stop()
	for range t.C {
		hdmiPresent := s.hdmi.read()
		s.link.Mu.Lock()
		s.session.Tick()
		s.video.tick(s.session)
		s.session.HDMISource(hdmiPresent)
		if source := s.session.Source(); source != s.lastSource {
			s.lastSource = source
			osServicesLogger.Info().Str("session", s.session.String()).Bool("owned", s.video.owned.Load()).
				Bool("presented", s.video.presented.Load()).Msg("video source changed")
			if browser := currentSession; source == osservices.SourcePhysical && browser != nil && browser.videoPlayout != nil {
				browser.videoPlayout.SetVideoMax(browser.videoPlayoutMax10ms)
			}
		}
		s.flushTerminalCredits()
		s.link.Mu.Unlock()
		s.link.Wake()
	}
}

// applySettings hands the settings and the browser's codec to the session.
func (s *osServicesService) applySettings() {
	s.applySettingsFor(currentSession)
}

func (s *osServicesService) applySettingsFor(browser *Session) {
	settings := s.config().sessionSettings(browserCodec(browser))
	s.do(func(session *osservices.Session) { session.ApplySettings(settings) })
}

// browserCodec is the codec a browser session negotiated.
func browserCodec(session *Session) osservices.Codec {
	if session != nil && session.codecMimeType == webrtc.MimeTypeH265 {
		return osservices.CodecH265
	}
	return osservices.CodecH264
}

// --- Platform -----------------------------------------------------------------

func (s *osServicesService) NowMS() int64 { return time.Since(s.start).Milliseconds() }
func (s *osServicesService) NowUS() int64 { return time.Since(s.start).Microseconds() }

func (s *osServicesService) FillRandom(b []byte) {
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
}

func (s *osServicesService) PublicKey() ([]byte, bool) {
	return s.key.Public().(ed25519.PublicKey), true
}

func (s *osServicesService) Sign(message []byte) ([]byte, bool) {
	return ed25519.Sign(s.key, message), true
}

func (s *osServicesService) Write(envelope, head, body []byte) bool {
	return s.link.Write(envelope, head, body)
}

func (s *osServicesService) SessionEnded(reason string) {
	osServicesLogger.Info().Str("reason", reason).Msg("OS Services session ended")
	s.link.SessionEnded()
}

func (s *osServicesService) ResetTransport() { s.link.ResetTransport() }

// StateChanged may come without the session lock (the update relay).
func (s *osServicesService) StateChanged() {
	select {
	case s.stateSignal <- struct{}{}:
	default:
	}
}

func (s *osServicesService) ClipboardDone(id uint32, status osservices.ClipboardStatus, answered bool, text []byte, truncated bool) {
	wait, ok := s.clipboardWaits[id]
	if !ok {
		return
	}
	delete(s.clipboardWaits, id)
	wait <- clipboardResult{status: status, answered: answered, text: string(text), truncated: truncated}
}

// stateNotifier sends the browser the changed state, at most every 100 ms.
func (s *osServicesService) stateNotifier() {
	var last string
	for range s.stateSignal {
		state := currentVideoState()
		if status := state.OSServices; status != nil && status.Connected && !status.ApprovalPending && status.Sender != nil {
			s.noteSender(status.Sender.Version)
		}
		if text := fmt.Sprintf("%+v", state); text != last {
			last = text
			writeJSONRPCEvent("videoInputState", state, currentSession)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// --- State for the browser ------------------------------------------------------

type osServicesSenderJSON struct {
	Version  string   `json:"version"`
	Displays []string `json:"displays"`
}

type osServicesStatusJSON struct {
	Enabled   bool                  `json:"enabled"`
	Sender    *osServicesSenderJSON `json:"sender,omitempty"`
	Connected bool                  `json:"connected"`
	Video     bool                  `json:"video"`
	// VideoSchedule: the shown stream follows setVideoSchedule.
	VideoSchedule   bool   `json:"videoSchedule"`
	VideoRegistered bool   `json:"videoRegistered"`
	VideoError      string `json:"videoError,omitempty"`
	Clipboard       bool   `json:"clipboard"`
	ApprovalPending bool   `json:"approvalPending"`
	Fingerprint     string `json:"fingerprint"`
	OS              string `json:"os,omitempty"`
	// BrowserCodecNotOffered: this browser session negotiated H.265 and
	// the sender shows video without it. A new session takes H.264
	// (resolveCodec), so the browser connects again.
	BrowserCodecNotOffered bool `json:"browserCodecNotOffered,omitempty"`
}

type guestClipboardJSON struct {
	Read  bool `json:"read"`
	Write bool `json:"write"`
	// Primary: a write also sets the primary selection, so the paste
	// shortcut for Linux is Shift+Insert.
	Primary bool   `json:"primary"`
	OS      string `json:"os"`
}

type guestFileJSON struct {
	Receive bool `json:"receive"`
}

// rpcVideoState is videoInputState and the getVideoState answer: the video
// state, and on a KVM with OS Services the source and the sender.
type rpcVideoState struct {
	Ready          bool    `json:"ready"`
	Streaming      int     `json:"streaming"`
	Error          string  `json:"error,omitempty"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	FramePerSecond float64 `json:"fps"`

	Source         string                `json:"source,omitempty"`
	OSServices     *osServicesStatusJSON `json:"osServices,omitempty"`
	GuestClipboard *guestClipboardJSON   `json:"guestClipboard,omitempty"`
	GuestTerminal  bool                  `json:"guestTerminal,omitempty"`
	GuestFile      *guestFileJSON        `json:"guestFile,omitempty"`
	GuestUpdate    any                   `json:"guestUpdate,omitempty"`
}

func currentVideoState() rpcVideoState {
	v := lastVideoState
	state := rpcVideoState{
		Ready:          v.Ready,
		Streaming:      int(v.Streaming),
		Error:          v.Error,
		Width:          v.Width,
		Height:         v.Height,
		FramePerSecond: v.FramePerSecond,
	}
	if osServices == nil {
		return state
	}
	var st osservices.State
	osServices.do(func(session *osservices.Session) { st = session.State() })
	state.Source = st.Source.String()
	switch st.Source {
	case osservices.SourceGuest:
		state.Ready = st.StreamStarted
		state.Error = ""
		if st.StreamStarted {
			state.Width = int(st.StreamWidth)
			state.Height = int(st.StreamHeight)
			state.FramePerSecond = float64(st.StreamFPS)
		}
	case osservices.SourceSwitchingToGuest, osservices.SourceSwitchingToPhysical:
		// The hardware capture's state during a switch is no signal, which
		// the browser does not show then.
		state.Ready = false
		state.Error = ""
	}
	status := &osServicesStatusJSON{
		Enabled:         osServices.config().Enabled,
		Connected:       st.Connected,
		Video:           st.Source == osservices.SourceGuest,
		VideoSchedule:   st.StreamSchedule,
		VideoRegistered: st.VideoRegistered,
		VideoError:      st.VideoError,
		Clipboard:       st.Clipboard,
		ApprovalPending: st.ApprovalPending,
		Fingerprint:     st.Fingerprint,
	}
	if st.ClipboardOS != osservices.OSUnknown {
		status.OS = st.ClipboardOS.String()
	}
	if session := currentSession; session != nil && session.codecMimeType == webrtc.MimeTypeH265 {
		status.BrowserCodecNotOffered = st.VideoRegistered &&
			st.VideoCodecFlags&osservices.VideoCodecFlagH265 == 0 && osServices.config().VideoEnabled
	}
	if st.SenderInfo {
		displays := st.Displays
		if displays == nil {
			displays = []string{}
		}
		status.Sender = &osServicesSenderJSON{Version: st.SenderVersion, Displays: displays}
	}
	state.OSServices = status
	if st.Clipboard {
		state.GuestClipboard = &guestClipboardJSON{
			Read:    st.ClipboardFlags&osservices.ClipboardFlagRead != 0,
			Write:   st.ClipboardFlags&osservices.ClipboardFlagWrite != 0,
			Primary: st.ClipboardFlags&osservices.ClipboardFlagPrimary != 0,
			OS:      st.ClipboardOS.String(),
		}
	}
	state.GuestTerminal = st.Terminal
	if st.FileReceive {
		state.GuestFile = &guestFileJSON{Receive: true}
	}
	if update := osServicesUpdateState(st); update != nil {
		state.GuestUpdate = update
	}
	return state
}

// --- RPC ------------------------------------------------------------------------

func requireOSServices() (*osServicesService, error) {
	if osServices == nil {
		return nil, errors.New("OS Services unavailable")
	}
	return osServices, nil
}

func rpcGetOsServicesSettings() (OSServicesConfig, error) {
	s, err := requireOSServices()
	if err != nil {
		return OSServicesConfig{}, err
	}
	return s.config(), nil
}

type osServicesSettingsEvent struct {
	Sequence uint32           `json:"sequence"`
	Settings OSServicesConfig `json:"settings"`
}

func rpcSetOsServicesSettings(settings map[string]any) (OSServicesConfig, error) {
	s, err := requireOSServices()
	if err != nil {
		return OSServicesConfig{}, err
	}
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	current := s.config()
	merged, err := mergeOSServicesConfig(current, settings)
	if err != nil {
		return current, err
	}
	if merged == current {
		return current, nil
	}
	// While the gadget changes, the config holds the new switch, and a save
	// from another call can write it. So a change that is taken back is
	// saved too.
	takeBack := func() {
		storeOSServicesConfig(current)
		if err := SaveConfig(); err != nil {
			osServicesLogger.Warn().Err(err).Msg("cannot save the OS Services settings that were taken back")
		}
	}
	// The gadget reads the switch from the config. As for the USB devices,
	// the gadget changes first and the settings are saved after it, so a
	// gadget that refuses the change leaves the settings as they were.
	updateGadget := func() error {
		osServicesNoteKVMRestart()
		return updateUsbGadgetOnly()
	}
	if merged.Enabled != current.Enabled {
		if err := gadget.CheckExternalFunction(merged.Enabled); err != nil {
			return current, err
		}
	}
	storeOSServicesConfig(merged)
	if merged.Enabled != current.Enabled {
		if err := updateGadget(); err != nil {
			takeBack()
			if again := updateGadget(); again != nil {
				osServicesLogger.Warn().Err(again).Msg("cannot put the gadget back after a refused OS Services switch")
			}
			return current, fmt.Errorf("failed to write gadget config: %w", err)
		}
	}
	if err := SaveConfig(); err != nil {
		takeBack()
		if merged.Enabled != current.Enabled {
			if again := updateGadget(); again != nil {
				osServicesLogger.Warn().Err(again).Msg("cannot put the gadget back after a failed save")
			}
		}
		return current, fmt.Errorf("failed to save config: %w", err)
	}
	s.applySettings()
	s.announceSettings(merged)
	return merged, nil
}

func storeOSServicesConfig(settings OSServicesConfig) {
	configLock.Lock()
	config.OSServices = &settings
	configLock.Unlock()
}

func osServicesEnabled() bool {
	return osServices != nil && osServices.config().Enabled
}

func (s *osServicesService) switchWithUsbDevices(enabled bool, devices usbgadget.Devices) error {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if err := gadget.CheckDeviceSet(devices, enabled); err != nil {
		return err
	}
	current := s.config()
	previousDevices := *config.UsbDevices
	merged := current
	merged.Enabled = enabled
	storeOSServicesConfig(merged)
	if err := applyUsbDevices(devices); err != nil {
		storeOSServicesConfig(current)
		if again := applyUsbDevices(previousDevices); again != nil {
			osServicesLogger.Warn().Err(again).Msg("cannot put the gadget back after a refused change of the USB devices and OS Services")
		}
		return err
	}
	s.applySettings()
	s.announceSettings(merged)
	return nil
}

// announceSettings tells the browser the settings; the caller holds
// settingsMu.
func (s *osServicesService) announceSettings(settings OSServicesConfig) {
	s.settingsSequence++
	event := osServicesSettingsEvent{Sequence: s.settingsSequence, Settings: settings}
	go writeJSONRPCEvent("osServicesSettings", event, currentSession)
	s.StateChanged()
}

// osServicesLastSenderAge is how old the stored time of the last sender can
// be before a session of the same version writes it again.
const osServicesLastSenderAge = time.Hour

// noteSender stores the sender of an approved session, so that the KVM
// knows later that a sender was installed.
func (s *osServicesService) noteSender(version string) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	current := s.config()
	if current.LastSenderVersion == version {
		if at, err := time.Parse(time.RFC3339, current.LastSenderAt); err == nil && time.Since(at) < osServicesLastSenderAge {
			return
		}
	}
	current.LastSenderVersion = version
	current.LastSenderAt = time.Now().UTC().Format(time.RFC3339)
	configLock.Lock()
	stored := current
	config.OSServices = &stored
	configLock.Unlock()
	if err := SaveConfig(); err != nil {
		osServicesLogger.Warn().Err(err).Msg("cannot store the last OS Services sender")
		return
	}
	s.announceSettings(current)
}

var (
	errClipboardUnavailable = errors.New("no OS Services clipboard is connected")
	errClipboardDisabled    = errors.New("clipboard sharing is turned off in the OS Services settings")
	errClipboardNoAnswer    = errors.New("the target computer's clipboard did not answer in time")
)

func osServicesClipboardOS() osservices.TargetOS {
	if osServices == nil {
		return osservices.OSUnknown
	}
	target := osservices.OSUnknown
	osServices.do(func(session *osservices.Session) { target = session.State().ClipboardOS })
	return target
}

func (s *osServicesService) clipboardCall(text []byte, set bool) (clipboardResult, error) {
	wait := make(chan clipboardResult, 1)
	var startErr error
	s.do(func(session *osservices.Session) {
		id, status := session.ClipboardRequest(text, set)
		switch {
		case id != 0:
			s.clipboardWaits[id] = wait
		case !session.Settings().ClipboardEnabled:
			startErr = errClipboardDisabled
		case status == osservices.ClipboardUnsupported:
			startErr = errClipboardUnavailable
		default:
			startErr = errors.New("the clipboard request could not be sent")
		}
	})
	if startErr != nil {
		return clipboardResult{}, startErr
	}
	select {
	case result := <-wait:
		if !result.answered {
			open := false
			s.do(func(session *osservices.Session) { open = session.Open() })
			if open {
				return result, errClipboardNoAnswer
			}
			return result, errClipboardUnavailable
		}
		return result, nil
	case <-time.After(osServicesClipboardWait):
		return clipboardResult{}, errClipboardNoAnswer
	}
}

type guestClipboardGetResult struct {
	Status    string `json:"status"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

func rpcGuestClipboardGet() (guestClipboardGetResult, error) {
	s, err := requireOSServices()
	if err != nil {
		return guestClipboardGetResult{}, errClipboardUnavailable
	}
	result, err := s.clipboardCall(nil, false)
	if err != nil {
		return guestClipboardGetResult{}, err
	}
	answer := guestClipboardGetResult{Status: result.status.String(), Truncated: result.truncated}
	if result.status == osservices.ClipboardOK {
		answer.Text = result.text
	}
	return answer, nil
}

type guestClipboardSetResult struct {
	Status string `json:"status"`
}

func rpcGuestClipboardSet(text string) (guestClipboardSetResult, error) {
	s, err := requireOSServices()
	if err != nil {
		return guestClipboardSetResult{}, errClipboardUnavailable
	}
	if len(text) > osservices.ClipboardMaxText {
		return guestClipboardSetResult{}, fmt.Errorf("clipboard text exceeds %d bytes", osservices.ClipboardMaxText)
	}
	if !osservices.UTF8Valid([]byte(text)) {
		return guestClipboardSetResult{}, errors.New("clipboard text is not valid UTF-8")
	}
	result, err := s.clipboardCall([]byte(text), true)
	if err != nil {
		return guestClipboardSetResult{}, err
	}
	return guestClipboardSetResult{Status: result.status.String()}, nil
}

// --- Helpers for the rest of the firmware ----------------------------------------

// osServicesOwnsVideo reports whether service video owns the display: the
// hardware capture stays off and its frames go nowhere.
func osServicesOwnsVideo() bool {
	return osServices != nil && osServices.video.owned.Load()
}

// osServicesDisplayEDID is the EDID of the KVM display while service video
// owns it, else "".
func osServicesDisplayEDID() string {
	if osServices == nil {
		return ""
	}
	if edid, ok := osServices.video.edid.Load().(string); ok {
		return edid
	}
	return ""
}

// osServicesPrefersH264: a sender shows video without H.265, so a new
// browser session takes H.264.
func osServicesPrefersH264() bool {
	if osServices == nil {
		return false
	}
	prefer := false
	osServices.do(func(session *osservices.Session) {
		st := session.State()
		prefer = st.VideoRegistered && st.VideoCodecFlags&osservices.VideoCodecFlagH265 == 0 &&
			session.Settings().VideoEnabled
	})
	return prefer
}

// osServicesBrowserChanged: a browser session connected; it needs the codec
// it negotiated. currentSession may not point at it yet.
func osServicesBrowserChanged(session *Session) {
	if osServices == nil {
		return
	}
	osServices.browserChanged(session)
}

func (s *osServicesService) browserChanged(session *Session) {
	if session.VideoTrack == nil {
		return
	}
	s.do(func(session *osservices.Session) { session.VideoSchedule(0, 0) })
	s.applySettingsFor(session)
}

// osServicesKeyframeRequest: the browser lost video (PLI or FIR).
func osServicesKeyframeRequest() {
	if osServicesOwnsVideo() {
		osServices.video.wantKeyframe()
	}
}
