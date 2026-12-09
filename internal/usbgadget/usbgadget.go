// Package usbgadget provides a high-level interface to manage USB gadgets
// THIS PACKAGE IS FOR INTERNAL USE ONLY AND ITS API MAY CHANGE WITHOUT NOTICE
package usbgadget

import (
	"context"
	"maps"
	"os"
	"path"
	"time"

	"github.com/jetkvm/kvm/internal/logging"
	"github.com/jetkvm/kvm/internal/sync"

	"github.com/rs/zerolog"
)

// Devices is a struct that represents the USB devices that can be enabled on a USB gadget.
type Devices struct {
	AbsoluteMouse bool `json:"absolute_mouse"`
	RelativeMouse bool `json:"relative_mouse"`
	Keyboard      bool `json:"keyboard"`
	MassStorage   bool `json:"mass_storage"`
	SerialConsole bool `json:"serial_console"`
	Audio         bool `json:"audio"`
	Camera        bool `json:"camera"`
	Microphone    bool `json:"microphone"`
}

// Config is a struct that represents the customizations for a USB gadget.
// TODO: rename to something else that won't confuse with the USB gadget configuration
type Config struct {
	VendorId      string `json:"vendor_id"`
	ProductId     string `json:"product_id"`
	SerialNumber  string `json:"serial_number"`
	Manufacturer  string `json:"manufacturer"`
	Product       string `json:"product"`
	Configuration string `json:"configuration"`

	strictMode bool // when it's enabled, all warnings will be converted to errors
	isEmpty    bool
}

var defaultUsbGadgetDevices = Devices{
	AbsoluteMouse: true,
	Keyboard:      true,
	MassStorage:   true,
	Audio:         false,
}

type KeysDownState struct {
	Modifier byte      `json:"modifier"`
	Keys     ByteSlice `json:"keys"`
}

// UsbGadget is a struct that represents a USB gadget.
type UsbGadget struct {
	name          string
	udc           string
	kvmGadgetPath string
	configC1Path  string

	configMap    map[string]gadgetConfigItem
	customConfig Config

	configLock sync.Mutex

	// Descriptor lock order: configLock (rebind only), keyboardMutex (keyboard
	// reports only), hidLifecycle, then the per-device file lock. Never nest
	// lifecycle read locks or hold one across the blocking LED Read. Rebind
	// takes no keyboardMutex, so admitted keyboard work can finish first.
	hidLifecycle sync.RWMutex
	hidOpens     hidOpenTracker
	// nil uses os.OpenFile; overridden by lifecycle tests without device access.
	hidOpenFile func(string, int, os.FileMode) (*os.File, error)

	keyboardHidFile         *os.File
	keyboardLock            sync.Mutex
	wakeHidFile             *os.File
	wakeHidLock             sync.Mutex
	absMouseHidFile         *os.File
	absMouseLock            sync.Mutex
	absMouseButtons         uint8
	absMouseRelativeButtons uint8
	// absMouseButtons and absMouseRelativeButtons are the buttons that the
	// last input asked for, in report 1 and in report 3. A write that times
	// out reaches no computer, so the two fields below record what the
	// computer has, and the next report or release sends the difference.
	//
	// absMouseLeftUnsent: the computer did not take the report 1 that
	// released the left button, so it can still have that button down.
	absMouseLeftUnsent bool
	// absMouseRelativeHost: the buttons of the last report 3 that the
	// computer took, or absMouseRelativeUnknown.
	absMouseRelativeHost   uint8
	absMouseRelativeActive bool
	// absMouseFar: pointer lock moved the pointer of the computer, so the
	// next position is far from it.
	absMouseFar     bool
	absMouseX       int
	absMouseY       int
	relMouseHidFile *os.File
	relMouseLock    sync.Mutex
	relMouseButtons uint8

	keyboardState byte          // keyboard latched state (NumLock, CapsLock, ScrollLock, Compose, Kana)
	keysDownState KeysDownState // keyboard dynamic state (modifier keys and pressed keys)

	kbdAutoReleaseLock   sync.Mutex
	kbdAutoReleaseTimers map[byte]*time.Timer

	keyboardStateLock   sync.Mutex
	keyboardStateCtx    context.Context
	keyboardStateCancel context.CancelFunc

	enabledDevices   Devices
	effectiveDevices Devices
	layout           endpointLayout

	strictMode bool // only intended for testing for now

	absMouseAccumulatedWheelY float64

	lastUserInput     time.Time
	lastUserInputLock sync.RWMutex

	tx     *UsbGadgetTransaction
	txLock sync.Mutex

	// externalReady: the registered external function (FunctionFS) is
	// ready, so the configuration links it.
	externalReady bool
	// externalPrepared: the external function's driver holds the instance
	// open, with the descriptors for externalSpareIN. externalMustRelease:
	// its Release failed, so the driver is stopped but still open, and the
	// next configuration releases it first.
	externalPrepared    bool
	externalSpareIN     bool
	externalMustRelease bool

	onKeyboardStateChange *func(state KeyboardState)
	onKeysDownChange      *func(state KeysDownState)

	log *zerolog.Logger

	logSuppressionCounter map[string]int
	logSuppressionLock    sync.Mutex

	hidWriteTimeoutStreaks map[string]int
	hidWriteStreakLock     sync.Mutex
}

const configFSPath = "/sys/kernel/config"
const gadgetPath = "/sys/kernel/config/usb_gadget"

var defaultLogger = logging.GetSubsystemLogger("usbgadget")

// NewUsbGadget creates a new UsbGadget.
func NewUsbGadget(name string, enabledDevices *Devices, config *Config, logger *zerolog.Logger) *UsbGadget {
	return newUsbGadget(name, defaultGadgetConfig, enabledDevices, config, logger)
}

func newUsbGadget(name string, configMap map[string]gadgetConfigItem, enabledDevices *Devices, config *Config, logger *zerolog.Logger) *UsbGadget {
	if logger == nil {
		logger = defaultLogger
	}

	if enabledDevices == nil {
		enabledDevices = &defaultUsbGadgetDevices
	}

	if config == nil {
		config = &Config{isEmpty: true}
	}

	keyboardCtx, keyboardCancel := context.WithCancel(context.Background())

	configMap = deepCopyConfigMap(configMap)
	if f := registeredExternalFunction(); f != nil {
		configMap[f.Key] = f.configItem()
	}

	g := &UsbGadget{
		name:                 name,
		kvmGadgetPath:        path.Join(gadgetPath, name),
		configC1Path:         path.Join(gadgetPath, name, "configs/c.1"),
		configMap:            configMap,
		customConfig:         *config,
		configLock:           sync.Mutex{},
		keyboardLock:         sync.Mutex{},
		wakeHidLock:          sync.Mutex{},
		absMouseLock:         sync.Mutex{},
		relMouseLock:         sync.Mutex{},
		txLock:               sync.Mutex{},
		keyboardStateCtx:     keyboardCtx,
		keyboardStateCancel:  keyboardCancel,
		keyboardState:        0,
		keysDownState:        KeysDownState{Modifier: 0, Keys: []byte{0, 0, 0, 0, 0, 0}}, // must be initialized to hidKeyBufferSize (6) zero bytes
		kbdAutoReleaseTimers: make(map[byte]*time.Timer),
		enabledDevices:       *enabledDevices,
		lastUserInput:        time.Now(),
		log:                  logger,

		strictMode: config.strictMode,

		logSuppressionCounter: make(map[string]int),

		absMouseAccumulatedWheelY: 0,
		absMouseX:                 absMouseMax / 2,
		absMouseY:                 absMouseMax / 2,
	}
	if err := g.Init(); err != nil {
		logger.Error().Err(err).Msg("failed to init USB gadget")
		return nil
	}

	return g
}

func deepCopyConfigMap(configMap map[string]gadgetConfigItem) map[string]gadgetConfigItem {
	copied := make(map[string]gadgetConfigItem, len(configMap))
	for key, item := range configMap {
		item.attrs = maps.Clone(item.attrs)
		item.configAttrs = maps.Clone(item.configAttrs)
		copied[key] = item
	}
	return copied
}

// Close cleans up resources used by the USB gadget
func (u *UsbGadget) Close() error {
	// Cancel keyboard state context
	if u.keyboardStateCancel != nil {
		u.keyboardStateCancel()
	}

	// Stop auto-release timer
	u.kbdAutoReleaseLock.Lock()
	for _, timer := range u.kbdAutoReleaseTimers {
		if timer != nil {
			timer.Stop()
		}
	}
	u.kbdAutoReleaseTimers = make(map[byte]*time.Timer)
	u.kbdAutoReleaseLock.Unlock()

	// Close HID files
	if u.keyboardHidFile != nil {
		u.keyboardHidFile.Close()
		u.keyboardHidFile = nil
	}
	if u.wakeHidFile != nil {
		u.wakeHidFile.Close()
		u.wakeHidFile = nil
	}
	if u.absMouseHidFile != nil {
		u.absMouseHidFile.Close()
		u.absMouseHidFile = nil
	}
	if u.relMouseHidFile != nil {
		u.relMouseHidFile.Close()
		u.relMouseHidFile = nil
	}

	return nil
}

// ResetHIDFiles closes all open HID gadget file descriptors.
// After a UDC rebind, previously open /dev/hidg* handles may point to a stale
// transport endpoint and must be reopened before use.
func (u *UsbGadget) ResetHIDFiles() {
	u.keyboardLock.Lock()
	u.closeKeyboardHidFileLocked()
	unlockWithLog(&u.keyboardLock, u.log, "keyboardHidFile reset")

	u.wakeHidLock.Lock()
	u.closeWakeHidFileLocked()
	unlockWithLog(&u.wakeHidLock, u.log, "wakeHidFile reset")

	u.absMouseLock.Lock()
	if u.absMouseHidFile != nil {
		u.absMouseHidFile.Close()
		u.absMouseHidFile = nil
	}
	unlockWithLog(&u.absMouseLock, u.log, "absMouseHidFile reset")

	u.relMouseLock.Lock()
	if u.relMouseHidFile != nil {
		u.relMouseHidFile.Close()
		u.relMouseHidFile = nil
	}
	unlockWithLog(&u.relMouseLock, u.log, "relMouseHidFile reset")

	u.clearHidWriteTimeoutStreaks()
}
