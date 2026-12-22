package kvm

import (
	"fmt"
	"sync"
	"time"

	"github.com/jetkvm/kvm/internal/usbgadget"
)

var gadget *usbgadget.UsbGadget

func effectiveUsbDevices() *usbgadget.Devices {
	if config == nil || config.UsbDevices == nil {
		return nil
	}

	devices := *config.UsbDevices
	devices.PointerType = config.UsbPointerType
	if camera.faulted() {
		devices.Camera = false
	}
	return &devices
}

func syncUsbMediaServices() {
	if gadget == nil {
		return
	}
	d := gadget.EffectiveDevices()
	camera.sync(d.Camera)
	microphone.sync(d.Microphone)
}

func updateUsbGadgetOnly() error {
	camera.sync(false)
	setUSBRecoveryTimer(time.Now())
	err := gadget.UpdateGadgetConfig()
	// Reset recovery timer so auto-recovery doesn't interfere during
	// the host's USB re-enumeration window after a deliberate config change.
	setUSBRecoveryTimer(time.Now())
	syncUsbMediaServices()
	return err
}

func serialConsoleEnabled() bool {
	return config != nil && config.UsbDevices != nil && config.UsbDevices.SerialConsole
}

func effectiveAudioEnabled() bool {
	return config != nil &&
		config.UsbDevices != nil &&
		config.AudioEnabled &&
		config.UsbDevices.Audio
}

// initUsbGadget initializes the USB gadget.
// call it only after the config is loaded.
func initUsbGadget() {
	gadget = usbgadget.NewUsbGadget(
		"jetkvm",
		effectiveUsbDevices(),
		config.UsbConfig,
		usbLogger,
	)

	setUSBRecoveryTimer(time.Now())

	if present, known := gadget.IsUsbHostPresent(); known {
		lastHostOK = present
	}

	go func() {
		for {
			checkUSBState()
			time.Sleep(500 * time.Millisecond)
		}
	}()

	gadget.SetOnKeyboardStateChange(keyboardStateChanged)

	gadget.SetOnKeysDownChange(func(state usbgadget.KeysDownState) {
		if currentSession != nil {
			currentSession.enqueueKeysDownState(state)
			currentSession.resetKeepAliveTime()
		}
	})

	// open the keyboard hid file to listen for keyboard events
	if err := gadget.OpenKeyboardHidFile(); err != nil {
		usbLogger.Error().Err(err).Msg("failed to open keyboard hid file")
	}

	syncUsbMediaServices()
}

// rpcHidReport wraps a HID gadget call with the common guard (skip if USB not
// ready) and error suppression (swallow transient HID errors during rebind).
func rpcHidReport(fn func() error) error {
	if !usbReadyForHidReports() {
		return nil
	}
	if err := fn(); err != nil && !usbgadget.IsHIDTemporarilyUnavailableError(err) {
		return err
	}
	return nil
}

func rpcKeyboardReport(modifier byte, keys []byte) error {
	return rpcHidReport(func() error { return gadget.KeyboardReport(modifier, keys) })
}

func rpcKeypressReport(key byte, press bool) error {
	return rpcHidReport(func() error { return gadget.KeypressReport(key, press) })
}

func rpcAbsMouseReport(x int, y int, buttons uint8) error {
	return rpcHidReport(func() error { return gadget.AbsMouseReport(x, y, buttons) })
}

func rpcRelMouseReport(dx int8, dy int8, buttons uint8) error {
	return rpcHidReport(func() error { return gadget.RelMouseReport(dx, dy, buttons) })
}

func moveMouse(dx int8, dy int8) error {
	return rpcHidReport(func() error { return gadget.MoveMouse(dx, dy) })
}

func rpcWheelReport(wheelY int8, wheelX int8) error {
	return rpcHidReport(func() error {
		if gadget.HasAbsoluteWheel() {
			return gadget.AbsMouseWheelReport(wheelY, wheelX)
		}
		return gadget.RelMouseWheelReport(wheelY, wheelX)
	})
}

// A suspended host takes no HID reports until it resumes the bus. A report
// written before that times out and counts toward HID write recovery.
const wakeResumeTimeout = 2 * time.Second

type wakeTarget interface {
	GetUsbState() string
	IsBusSuspended() bool
	WakeHost() error
	TapShift() error
}

func rpcWakeHost(_ *Session, token *APIToken) error {
	if gadget == nil {
		return fmt.Errorf("USB gadget is not initialized")
	}
	admit := func() error { return nil }
	if token != nil {
		admit = func() error {
			if apiErr := apiInputError(token); apiErr != nil {
				return apiErr
			}
			return nil
		}
	}
	return wakeHost(gadget, wakeResumeTimeout, admit)
}

func wakeHost(target wakeTarget, resumeTimeout time.Duration, admit func() error) error {
	state := target.GetUsbState()
	if !usbgadget.IsUSBStateAttached(state) {
		return nil
	}

	if state != usbgadget.USBStateConfigured || target.IsBusSuspended() {
		if err := target.WakeHost(); err != nil {
			return err
		}
		if !waitForActiveBus(target, resumeTimeout) {
			return nil
		}
		if err := admit(); err != nil {
			return err
		}
		_ = target.TapShift()
		return nil
	}

	if err := target.TapShift(); err != nil && !usbgadget.IsHIDTemporarilyUnavailableError(err) {
		return err
	}
	return nil
}

func waitForActiveBus(target wakeTarget, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if target.GetUsbState() == usbgadget.USBStateConfigured && !target.IsBusSuspended() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func rpcGetKeyboardLedState() (state usbgadget.KeyboardState) {
	return gadget.GetKeyboardState()
}

func rpcGetKeysDownState() (state usbgadget.KeysDownState) {
	return gadget.GetKeysDownState()
}

var (
	usbState     = usbgadget.USBStateUnknown
	usbStateLock sync.Mutex

	usbEmulationDesired     = true
	lastUSBRecoveryTry      time.Time
	lastHidWriteRecoveryTry time.Time
	lastHostOK              bool
	sessionlessSoftCycles   int
	correctiveRebinds       int
)

func usbReadyForHidReports() bool {
	usbStateLock.Lock()
	state := usbState
	usbStateLock.Unlock()
	return usbgadget.IsUSBStateAttached(state)
}

func setUSBEmulationDesired(enabled bool) {
	usbStateLock.Lock()
	defer usbStateLock.Unlock()

	usbEmulationDesired = enabled
}

func setUSBRecoveryTimer(lastAttempt time.Time) {
	usbStateLock.Lock()
	defer usbStateLock.Unlock()

	lastUSBRecoveryTry = lastAttempt
}

func attemptUSBRecovery(state string) string {
	now := time.Now()
	hasFunction := gadget.HasFunction()

	usbStateLock.Lock()
	shouldRecover := usbgadget.ShouldAttemptUSBRecovery(state, usbEmulationDesired && hasFunction, lastUSBRecoveryTry, now)
	if shouldRecover {
		lastUSBRecoveryTry = now
	}
	usbStateLock.Unlock()

	if !shouldRecover {
		return state
	}

	udcBound, _ := gadget.IsUDCBound()
	gadgetAttached := gadget.IsGadgetAttachedToUDC()

	if udcBound && gadgetAttached {
		hostPresent, hostKnown := gadget.IsUsbHostPresent()
		hostOK := hostKnown && hostPresent

		usbStateLock.Lock()
		hostAppeared := hostOK && !lastHostOK
		lastHostOK = hostOK
		sessionlessSoftCycles++
		escalate := hostOK && (sessionlessSoftCycles == 6 || sessionlessSoftCycles%60 == 0)
		usbStateLock.Unlock()

		if escalate {
			usbLogger.Warn().
				Int("soft_cycles", sessionlessSoftCycles).
				Msg("host present but no session after repeated soft reconnects; escalating to UDC rebind")
		}

		if !hostAppeared && !escalate {
			usbLogger.Debug().
				Bool("host_present", hostPresent).
				Bool("host_known", hostKnown).
				Msg("no USB host session; soft-reconnecting gadget")
			if err := gadget.SoftReconnect(); err == nil {
				return gadget.GetUsbState()
			}
			usbLogger.Warn().Msg("soft reconnect failed; falling back to UDC rebind")
		}
	}

	usbLogger.Warn().
		Bool("udc_bound", udcBound).
		Bool("gadget_attached", gadgetAttached).
		Msg("USB gadget is detached while USB emulation should be enabled; rebinding USB gadget")

	// A config left with no linked function cannot be bound to a UDC, so the
	// rebind fails with EINVAL and every retry fails the same way. Fall
	// through to the reconfigure below, which relinks the functions and is
	// the only thing that repairs that state.
	rebound := true
	if err := gadget.RebindUsb(true); err != nil {
		rebound = false
		usbLogger.Warn().Err(err).Msg("failed to recover USB gadget by rebinding USB device controller; attempting full USB gadget reconfigure")
	}

	if rebound {
		// Clear stale /dev/hidg* handles from the pre-rebind gadget instance.
		// The next write/open must use the newly recreated device nodes.
		gadget.ResetHIDFiles()

		if tryReopenKeyboard("udc_rebind", false) {
			return gadget.GetUsbState()
		}

		usbLogger.Warn().Msg("keyboard HID file not ready after UDC rebind; attempting full USB gadget reconfigure")
	}

	if err := gadget.UpdateGadgetConfig(); err != nil {
		usbLogger.Warn().Err(err).Msg("failed to recover USB gadget with full gadget reconfigure")
		return gadget.GetUsbState()
	}
	gadget.ResetHIDFiles()

	if !tryReopenKeyboard("gadget_reconfigure", false) {
		usbLogger.Warn().Msg("keyboard HID file not ready after full USB recovery retry window")
	}

	return gadget.GetUsbState()
}

var usbRecoveryReopenDelays = []time.Duration{
	time.Second, time.Second, 2 * time.Second, 2 * time.Second,
	3 * time.Second, 3 * time.Second, 4 * time.Second, 4 * time.Second,
}

const keyboardProbeFailureLimit = 3

func tryReopenKeyboard(reason string, requireWritable bool) bool {
	probeFailures := 0
	for _, delay := range usbRecoveryReopenDelays {
		setUSBRecoveryTimer(time.Now())
		time.Sleep(delay)
		if err := gadget.ReopenKeyboardHidFile(); err != nil {
			usbLogger.Debug().Err(err).Str("reason", reason).Msg("keyboard HID file reopen failed")
			continue
		}
		if gadget.GetUsbState() != usbgadget.USBStateConfigured {
			if requireWritable {
				continue
			}
			usbLogger.Info().Str("reason", reason).Msg("keyboard HID file reopened successfully after USB recovery")
			return true
		}
		if err := gadget.VerifyKeyboardWritable(); err != nil {
			probeFailures++
			usbLogger.Warn().Err(err).Str("reason", reason).Int("probe_failures", probeFailures).
				Msg("keyboard HID file reopened but not writable")
			if probeFailures >= keyboardProbeFailureLimit {
				return false
			}
			continue
		}
		usbLogger.Info().Str("reason", reason).Msg("keyboard HID file reopened and verified writable after USB recovery")
		return true
	}
	return false
}

func attemptHidWriteRecovery(state string) string {
	if state != usbgadget.USBStateConfigured {
		gadget.ClearHidWriteTimeoutStreaks()
		return state
	}

	now := time.Now()

	usbStateLock.Lock()
	desired := usbEmulationDesired
	lastAttempt := lastHidWriteRecoveryTry
	usbStateLock.Unlock()

	timeouts := gadget.KeyboardWriteTimeoutStreak()
	if !usbgadget.ShouldEscalateHidWriteRecovery(state, desired, timeouts, lastAttempt, now) {
		return state
	}

	usbStateLock.Lock()
	lastHidWriteRecoveryTry = now
	usbStateLock.Unlock()

	if err := gadget.TakeHidWriteRecoveryAttempt(); err != nil {
		usbLogger.Warn().
			Int("consecutive_timeouts", timeouts).
			Msg(err.Error())
		return state
	}

	usbLogger.Warn().
		Int("consecutive_timeouts", timeouts).
		Msg("keyboard HID writes are timing out while USB is configured; reconnecting gadget")

	setUSBRecoveryTimer(time.Now())
	// A soft reconnect can restore HID while leaving mass-storage bulk
	// transfers stuck on this controller. Rebind so every function recovers.
	if err := gadget.RebindUsb(true); err == nil {
		if tryReopenKeyboard("hid_write_timeout_rebind", true) {
			return gadget.GetUsbState()
		}
	}

	usbLogger.Warn().Msg("keyboard HID writes still failing after UDC rebind; attempting full USB gadget reconfigure")

	if err := gadget.UpdateGadgetConfig(); err != nil {
		usbLogger.Warn().Err(err).Msg("failed to recover USB gadget with full gadget reconfigure")
		return gadget.GetUsbState()
	}
	gadget.ResetHIDFiles()

	if !tryReopenKeyboard("hid_write_timeout_reconfigure", true) {
		usbLogger.Warn().Msg("keyboard HID file not ready after full USB recovery retry window")
	}

	return gadget.GetUsbState()
}

func triggerUSBStateUpdate() {
	go func() {
		if currentSession == nil {
			usbLogger.Debug().Msg("No active RPC session, skipping USB state update")
			return
		}
		writeJSONRPCEvent("usbState", usbState, currentSession)
	}()
}

// Only accessed by the USB state poller.
var enumerationRecovery usbgadget.EnumerationRecovery

func attemptUSBEnumerationRecovery(state string) string {
	hostPresent, hostKnown := gadget.IsUsbHostPresent()
	now := time.Now()
	usbStateLock.Lock()
	shouldRecover := enumerationRecovery.ShouldAttempt(state, usbEmulationDesired, hostPresent, hostKnown, lastUSBRecoveryTry, now)
	if !shouldRecover {
		usbStateLock.Unlock()
		return state
	}
	lastUSBRecoveryTry = now
	defer func() { setUSBRecoveryTimer(time.Now()) }()

	udcBound, _ := gadget.IsUDCBound()
	usbLogger.Warn().Str("state", state).Bool("host_present", hostPresent).
		Bool("udc_bound", udcBound).Bool("gadget_attached", gadget.IsGadgetAttachedToUDC()).
		Msg("USB enumeration stalled; attempting one controller rebind")
	// Serialize the decision and rebind with setUSBEmulationDesired: a disable
	// request must either prevent recovery or unbind after recovery finishes.
	err := gadget.RebindUsb(true)
	usbStateLock.Unlock()
	if err != nil {
		usbLogger.Warn().Err(err).Msg("USB enumeration recovery rebind failed; automatic enumeration retry exhausted")
	} else if gadget.HasKeyboard() && !tryReopenKeyboard("enumeration_timeout", true) {
		usbLogger.Warn().Str("state", gadget.GetUsbState()).
			Msg("USB enumeration recovery did not restore a configured, writable keyboard; automatic enumeration retry exhausted")
	}
	// Without a keyboard, the next poll observes enumeration directly; probing
	// an intentionally disabled HID function would report a false failure.
	return gadget.GetUsbState()
}

func checkUSBState() {
	newState := gadget.GetUsbState()
	newState = attemptUSBEnumerationRecovery(newState)
	if newState == usbgadget.USBStateNotAttached {
		newState = attemptUSBRecovery(newState)
	} else {
		newState = attemptHidWriteRecovery(newState)
	}

	usbStateLock.Lock()
	defer usbStateLock.Unlock()

	attached := usbgadget.IsUSBStateAttached(newState)

	if newState == usbState {
		return
	}

	oldState := usbState
	usbState = newState
	usbLogger.Info().Str("from", oldState).Str("to", newState).Msg("USB state changed")

	if attached {
		openErr := gadget.OpenKeyboardHidFile()
		if openErr == nil {
			lastUSBRecoveryTry = time.Time{}
			sessionlessSoftCycles = 0
			correctiveRebinds = 0
		} else {
			now := time.Now()
			gate := usbgadget.USBRecoveryRetryInterval << min(correctiveRebinds, 6)
			if lastUSBRecoveryTry.IsZero() || now.Sub(lastUSBRecoveryTry) >= gate {
				correctiveRebinds++
				usbLogger.Warn().Err(openErr).Str("state", newState).Msg("HID chardev broken after state change, attempting corrective rebind")

				usbStateLock.Unlock()

				if err := rebindAndRecoverHID("hid-chardev-broken"); err != nil {
					usbLogger.Warn().Err(err).Msg("corrective rebind failed")
				}

				usbStateLock.Lock()
				usbState = gadget.GetUsbState()
			} else {
				usbState = oldState
				return
			}
		}
	}

	requestDisplayUpdate(false, "usb_state_changed")
	triggerUSBStateUpdate()
}

// rpcGetUSBState returns the state of the USB connection to the computer, as
// the device controller reports it: "configured" when the computer uses the
// JetKVM's USB devices, "suspended" when the USB connection is suspended,
// "not attached" when disconnected, or a state on the way to these. This is
// the USB connection state, not a determination of the computer's power state.
// A client that sends keyboard and mouse input over the API can use it to
// check whether the USB connection is ready.
func rpcGetUSBState() (state string) {
	return gadget.GetUsbState()
}
