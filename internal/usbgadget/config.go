package usbgadget

import (
	"cmp"
	"fmt"
	"os/exec"
	"unicode/utf8"
)

type gadgetConfigItem struct {
	order       uint
	device      string
	path        []string
	attrs       gadgetAttributes
	configAttrs gadgetAttributes
	configPath  []string
	reportDesc  []byte
	links       map[string][]string
	in          []endpointUse
}

type gadgetAttributes map[string]string

type gadgetConfigItemWithKey struct {
	key  string
	item gadgetConfigItem
}

type orderedGadgetConfigItems []gadgetConfigItemWithKey

var defaultGadgetConfig = withCameraConfigItems(map[string]gadgetConfigItem{
	"base": {
		order: 0,
		attrs: gadgetAttributes{
			"bcdUSB":    "0x0200", // USB 2.0
			"idVendor":  "0x1d6b", // The Linux Foundation
			"idProduct": "0x0104", // Multifunction Composite Gadget
			"bcdDevice": "0x0100", // USB2
		},
		configAttrs: gadgetAttributes{
			"MaxPower":     "250",  // in unit of 2mA
			"bmAttributes": "0xa0", // bus-powered + remote wakeup
		},
	},
	"base_info": {
		order:      1,
		path:       []string{"strings", "0x409"},
		configPath: []string{"strings", "0x409"},
		attrs: gadgetAttributes{
			"serialnumber": "",
			"manufacturer": "JetKVM",
			"product":      "JetKVM USB Emulation Device",
		},
		configAttrs: gadgetAttributes{
			"configuration": "Config 1: HID",
		},
	},
	// keyboard HID
	"keyboard": keyboardConfig,
	// mouse HID
	"absolute_mouse": absoluteMouseConfig,
	// relative mouse HID
	"relative_mouse": relativeMouseConfig,
	// USB audio sink
	"audio": audioConfig,
	// mass storage
	"mass_storage_base": massStorageBaseConfig,
	"mass_storage_lun0": massStorageLun0Config,
	// serial console (CDC-ACM)
	"serial_console": serialConsoleConfig,
})

func (item gadgetConfigItem) isFunction() bool {
	return item.device != "" && item.configPath != nil
}

func (u *UsbGadget) isGadgetConfigItemEnabled(itemKey string) bool {
	return u.itemEnabled(itemKey, u.effectiveDevices, u.externalReady)
}

func (u *UsbGadget) hasFunction() bool {
	for key, item := range u.configMap {
		if item.isFunction() && u.isGadgetConfigItemEnabled(key) {
			return true
		}
	}
	return false
}

func (u *UsbGadget) HasFunction() bool {
	u.configLock.Lock()
	defer u.configLock.Unlock()
	return u.hasFunction()
}

func (u *UsbGadget) loadGadgetConfig() {
	if u.customConfig.isEmpty {
		u.log.Trace().Msg("using default gadget config")
		return
	}

	u.configMap["base"].attrs["idVendor"] = u.customConfig.VendorId
	u.configMap["base"].attrs["idProduct"] = u.customConfig.ProductId

	u.configMap["base_info"].attrs["serialnumber"] = u.customConfig.SerialNumber
	u.configMap["base_info"].attrs["manufacturer"] = u.customConfig.Manufacturer
	u.configMap["base_info"].attrs["product"] = u.customConfig.Product
	u.configMap["base_info"].configAttrs["configuration"] = u.customConfig.Configuration
	u.configMap["audio"].attrs["function_name"] = audioFunctionName(u.customConfig.Product) + "\n"
}

// audioFunctionName fits the product name into the audio function's 31-byte
// field without splitting a UTF-8 character.
func audioFunctionName(product string) string {
	name := cmp.Or(product, "USB Audio")
	if len(name) > 31 {
		end := 31
		for !utf8.RuneStart(name[end]) {
			end--
		}
		name = name[:end]
	}
	return name
}

func (u *UsbGadget) SetGadgetConfig(config *Config) {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	if config == nil {
		return // nothing to do
	}

	u.customConfig = *config
	u.loadGadgetConfig()
}

func (u *UsbGadget) SetGadgetDevices(devices *Devices) {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	if devices == nil {
		return // nothing to do
	}

	u.enabledDevices = *devices
}

// GetConfigPath returns the path to the config item.
func (u *UsbGadget) GetConfigPath(itemKey string) (string, error) {
	item, ok := u.configMap[itemKey]
	if !ok {
		return "", fmt.Errorf("config item %s not found", itemKey)
	}
	return joinPath(u.kvmGadgetPath, item.configPath), nil
}

// GetPath returns the path to the item.
func (u *UsbGadget) GetPath(itemKey string) (string, error) {
	item, ok := u.configMap[itemKey]
	if !ok {
		return "", fmt.Errorf("config item %s not found", itemKey)
	}
	return joinPath(u.kvmGadgetPath, item.path), nil
}

// OverrideGadgetConfig overrides the gadget config for the given item and attribute.
// It returns an error if the item is not found or the attribute is not found.
// It returns true if the attribute is overridden, false otherwise.
func (u *UsbGadget) OverrideGadgetConfig(itemKey string, itemAttr string, value string) (error, bool) {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	// get it as a pointer
	_, ok := u.configMap[itemKey]
	if !ok {
		return fmt.Errorf("config item %s not found", itemKey), false
	}

	if u.configMap[itemKey].attrs[itemAttr] == value {
		return nil, false
	}

	u.configMap[itemKey].attrs[itemAttr] = value
	u.log.Info().Str("itemKey", itemKey).Str("itemAttr", itemAttr).Str("value", value).Msg("overriding gadget config")

	return nil, true
}

func mountConfigFS(path string) error {
	err := exec.Command("mount", "-t", "configfs", "none", path).Run()
	if err != nil {
		return fmt.Errorf("failed to mount configfs: %w", err)
	}
	return nil
}

func (u *UsbGadget) Init() error {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	u.loadGadgetConfig()

	udcs := getUdcs()
	if len(udcs) < 1 {
		return u.logWarn("no udc found, skipping USB stack init", nil)
	}

	u.udc = udcs[0]

	u.syncMassStorageImageFromKernel()

	// A restarted process inherits the previous instance's gadget. Leave it
	// alone when it already matches, instead of dropping the host session.
	adopted, err := u.configureUsbGadget(true, false)
	if err != nil {
		return u.logError("unable to initialize USB stack", err)
	}
	if adopted {
		u.adoptLiveGadget()
	}

	return nil
}

func (u *UsbGadget) UpdateGadgetConfig() error {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	u.loadGadgetConfig()

	// Callers ask for this on config changes and as the recovery fallback,
	// so always rebind here even if the configfs tree looks untouched.
	_, err := u.configureUsbGadget(true, true)
	if err != nil {
		return u.logError("unable to update gadget config", err)
	}

	return nil
}

// configureUsbGadget reports whether it left an already matching, attached
// gadget bound instead of rebinding it.
func (u *UsbGadget) configureUsbGadget(resetUsb bool, forceRebind bool) (bool, error) {
	var adopted bool
	// Recovery can fall back here after a public rebind fails. Keep the entire
	// transaction behind the same drain gate, including its controller writes.
	err := u.withHIDRebind(func() error {
		var err error
		adopted, err = u.configureUsbGadgetLocked(resetUsb, forceRebind)
		return err
	})
	return adopted, err
}

func (u *UsbGadget) configureUsbGadgetLocked(resetUsb bool, forceRebind bool) (bool, error) {
	pointerType := u.configurePointerItem()
	u.applyEndpointLayout()
	u.externalReady = u.prepareExternalFunction()
	u.setExternalDeviceRevision()
	disconnected := false
	adopted := false
	attachAfterCommit := false
	err := u.WithTransaction(func() error {
		attachAfterCommit = u.tx.attachAfterCommit
		u.tx.MountConfigFS()
		u.tx.CreateConfigPath()
		u.tx.WriteGadgetConfig()
		if !resetUsb {
			return nil
		}

		if !forceRebind {
			pending, err := u.tx.HasPendingChanges()
			if err != nil {
				return err
			}
			if !pending && u.isGadgetLive() {
				// The configfs tree already matches and the gadget is bound and
				// attached. Leave the host session alone: every disconnect races
				// the mass storage function's kernel thread (#1360), so only pay
				// for it when the configuration actually changes.
				u.log.Info().Msg("USB gadget already configured and attached, skipping rebind")
				adopted = true
				return nil
			}
		}

		// Close HID descriptors before the unbind for the same reason as in
		// rebindUsb, then quiesce the host session before the controller
		// teardown so function drivers shut their endpoints down against a
		// live controller.
		u.ResetHIDFiles()
		_ = softDisconnect(u.udc)
		disconnected = true
		if !u.hasFunction() {
			return nil
		}
		if !attachAfterCommit {
			u.tx.RebindUsb(true)
		}
		return nil
	})
	if err == nil && attachAfterCommit && disconnected {
		err = u.rebindController(true)
		if err == nil && !u.IsGadgetAttachedToUDC() {
			err = u.attachGadget()
		}
	}
	if err != nil && disconnected && u.hasFunction() {
		_ = softConnect(u.udc)
	}
	if err == nil {
		u.pointerType = pointerType
	}
	// Either the rebind or the reconnect above re-enumerated the host.
	if disconnected {
		u.resetHidHandover()
	}
	return adopted && err == nil, err
}

// isGadgetLive reports whether the host can see the device as currently
// configured: the UDC driver is bound, the gadget is attached to it and the
// pull-up is on. The last check matters for a process that died between its
// soft disconnect and the rebind: the first two still hold, but the host
// sees nothing until something reconnects.
func (u *UsbGadget) isGadgetLive() bool {
	bound, err := u.IsUDCBound()
	return err == nil && bound && u.IsGadgetAttachedToUDC() && isPullupEnabled(u.udc)
}
