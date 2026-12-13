package kvm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jetkvm/kvm/internal/confparser"
	"github.com/jetkvm/kvm/internal/hidrpc"
	"github.com/jetkvm/kvm/internal/keyboard"
	"github.com/jetkvm/kvm/internal/logging"
	"github.com/jetkvm/kvm/internal/native"
	"github.com/jetkvm/kvm/internal/network/types"
	"github.com/jetkvm/kvm/internal/sync"
	"github.com/jetkvm/kvm/internal/tesmart"
	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/jetkvm/kvm/internal/wireguard"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	DefaultAPIURL = "https://api.jetkvm.com"
)

type WakeOnLanDevice struct {
	Name        string `json:"name"`
	MacAddress  string `json:"macAddress"`
	BroadcastIP string `json:"broadcastIP,omitempty"`
}

// Constants for keyboard macro limits
const (
	MaxMacrosPerDevice = 25
	MaxStepsPerMacro   = 10
	MinStepDelay       = 50
	MaxStepDelay       = 2000
)

type KeyboardMacroStep struct {
	Keys      []string `json:"keys"`
	Modifiers []string `json:"modifiers"`
	Delay     int      `json:"delay"`
}

func (s *KeyboardMacroStep) Validate() error {
	if s.Delay < MinStepDelay {
		s.Delay = MinStepDelay
	} else if s.Delay > MaxStepDelay {
		s.Delay = MaxStepDelay
	}

	return nil
}

type KeyboardMacro struct {
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	Steps     []KeyboardMacroStep `json:"steps"`
	SortOrder int                 `json:"sortOrder,omitempty"`
}

func (m *KeyboardMacro) Validate(stored []KeyboardMacroStep) error {
	if m.Name == "" {
		return fmt.Errorf("macro name cannot be empty")
	}

	if len(m.Steps) == 0 {
		return fmt.Errorf("macro must have at least one step")
	}

	if len(m.Steps) > MaxStepsPerMacro {
		return fmt.Errorf("too many steps in macro (max %d)", MaxStepsPerMacro)
	}

	unused := slices.Clone(stored)
	for i := range m.Steps {
		keys := m.Steps[i].Keys
		if len(keys) > hidrpc.HidKeyBufferSize {
			j := slices.IndexFunc(unused, func(old KeyboardMacroStep) bool { return slices.Equal(old.Keys, keys) })
			if j < 0 {
				return fmt.Errorf("invalid step %d: too many keys in step (max %d)", i+1, hidrpc.HidKeyBufferSize)
			}
			unused = slices.Delete(unused, j, j+1)
		}
		if err := m.Steps[i].Validate(); err != nil {
			return fmt.Errorf("invalid step %d: %w", i+1, err)
		}
	}

	return nil
}

type Config struct {
	CloudURL             string                `json:"cloud_url"`
	UpdateAPIURL         string                `json:"update_api_url"`
	CloudAppURL          string                `json:"cloud_app_url"`
	CloudToken           string                `json:"cloud_token"`
	TailscaleEnabled     bool                  `json:"tailscale_enabled,omitempty"`
	TailscaleControlURL  string                `json:"tailscale_control_url,omitempty"`
	TailscaleExitNode    bool                  `json:"tailscale_exit_node,omitempty"`
	NetbirdEnabled       bool                  `json:"netbird_enabled,omitempty"`
	NetbirdManagementURL string                `json:"netbird_management_url,omitempty"`
	VNCEnabled           bool                  `json:"vnc_enabled,omitempty"`
	VNCPassword          string                `json:"vnc_password,omitempty"`
	GoogleIdentity       string                `json:"google_identity"`
	JigglerEnabled       bool                  `json:"jiggler_enabled"`
	JigglerConfig        *JigglerConfig        `json:"jiggler_config"`
	AutoUpdateEnabled    bool                  `json:"auto_update_enabled"`
	IncludePreRelease    bool                  `json:"include_pre_release"`
	HashedPassword       string                `json:"hashed_password"`
	LocalAuthToken       string                `json:"local_auth_token"`
	LocalAuthMode        string                `json:"localAuthMode"` //TODO: fix it with migration
	LocalAuthIdleMinutes int                   `json:"local_auth_idle_minutes"`
	LocalLoopbackOnly    bool                  `json:"local_loopback_only"`
	LocalAccessDisabled  bool                  `json:"local_access_disabled,omitempty"`
	ExtraHostnames       []string              `json:"extra_hostnames,omitempty"`
	WakeOnLanDevices     []WakeOnLanDevice     `json:"wake_on_lan_devices"`
	KeyboardMacros       []KeyboardMacro       `json:"keyboard_macros"`
	KeyboardLayout       string                `json:"keyboard_layout"`
	KeyboardTargetSystem string                `json:"keyboard_target_system"`
	EdidString           string                `json:"hdmi_edid_string"`
	ActiveExtension      string                `json:"active_extension"`
	DisplayRotation      string                `json:"display_rotation"`
	DisplayMaxBrightness int                   `json:"display_max_brightness"`
	DisplayDimAfterSec   int                   `json:"display_dim_after_sec"`
	DisplayOffAfterSec   int                   `json:"display_off_after_sec"`
	DisplaySchedule      DisplaySchedule       `json:"display_schedule"`
	TLSMode              string                `json:"tls_mode"` // options: "self-signed", "user-defined", ""
	UsbConfig            *usbgadget.Config     `json:"usb_config"`
	UsbDevices           *usbgadget.Devices    `json:"usb_devices"`
	NetworkConfig        *types.NetworkConfig  `json:"network_config"`
	DefaultLogLevel      string                `json:"default_log_level"`
	VideoSleepAfterSec   int                   `json:"video_sleep_after_sec"`
	VideoQualityFactor   float64               `json:"video_quality_factor"`
	VideoCodecPreference string                `json:"video_codec_preference"`
	HideDisplayWhenIdle  bool                  `json:"host_display_disable_when_idle"`
	NativeMaxRestart     uint                  `json:"native_max_restart_attempts"`
	MqttConfig           *MQTTConfig           `json:"mqtt_config"`
	WireguardConfig      *wireguard.Config     `json:"wireguard_config"`
	AudioEnabled         bool                  `json:"audio_enabled"`
	OSServices           *OSServicesConfig     `json:"os_services"`
	APIAccess            APIAccessConfig       `json:"api_access"`
	UsbPointerType       usbgadget.PointerType `json:"usb_pointer_type"`
	HdmiSwitch           *tesmart.Config       `json:"hdmi_switch"`
}

// GetUpdateAPIURL returns the update API URL
func (c *Config) GetUpdateAPIURL() string {
	if c.UpdateAPIURL == "" {
		return DefaultAPIURL
	}
	return strings.TrimSuffix(c.UpdateAPIURL, "/") + "/releases"
}

// GetDisplayRotation returns the display rotation
func (c *Config) GetDisplayRotation() uint16 {
	rotationInt, err := strconv.ParseUint(c.DisplayRotation, 10, 16)
	if err != nil {
		logger.Warn().Err(err).Msg("invalid display rotation, using default")
		return 270
	}
	return uint16(rotationInt)
}

// SetDisplayRotation sets the display rotation
func (c *Config) SetDisplayRotation(rotation string) error {
	_, err := strconv.ParseUint(rotation, 10, 16)
	if err != nil {
		logger.Warn().Err(err).Msg("invalid display rotation, using default")
		return err
	}
	c.DisplayRotation = rotation
	return nil
}

var configPath = "/userdata/kvm_config.json"

// it's a temporary solution to avoid sharing the same pointer
// we should migrate to a proper config solution in the future
var (
	defaultJigglerConfig = JigglerConfig{
		InactivityLimitSeconds: 60,
		JitterPercentage:       25,
		ScheduleCronTab:        "0 * * * * *",
		Timezone:               "UTC",
	}
	defaultUsbConfig = usbgadget.Config{
		VendorId:      "0x1d6b", //The Linux Foundation
		ProductId:     "0x0104", //Multifunction Composite Gadget
		SerialNumber:  "",
		Manufacturer:  "JetKVM",
		Product:       "USB Emulation Device",
		Configuration: "Config 1: HID",
	}
	defaultUsbDevices = usbgadget.Devices{
		AbsoluteMouse: true,
		RelativeMouse: true,
		Keyboard:      true,
		MassStorage:   true,
		Audio:         true,
		Camera:        true,
		Microphone:    true,
	}
)

func getDefaultConfig() Config {
	return Config{
		CloudURL:             DefaultAPIURL,
		UpdateAPIURL:         DefaultAPIURL,
		CloudAppURL:          "https://app.jetkvm.com",
		AutoUpdateEnabled:    true, // Set a default value
		ActiveExtension:      "",
		KeyboardMacros:       []KeyboardMacro{},
		DisplayRotation:      "270",
		KeyboardLayout:       "en-US",
		KeyboardTargetSystem: keyboard.SystemWindows,
		DisplayMaxBrightness: 64,
		DisplayDimAfterSec:   120,  // 2 minutes
		DisplayOffAfterSec:   1800, // 30 minutes
		DisplaySchedule:      defaultDisplaySchedule,
		JigglerEnabled:       false,
		// This is the "Standard" jiggler option in the UI
		JigglerConfig: func() *JigglerConfig { c := defaultJigglerConfig; return &c }(),
		TLSMode:       "",
		UsbConfig:     func() *usbgadget.Config { c := defaultUsbConfig; return &c }(),
		UsbDevices:    func() *usbgadget.Devices { c := defaultUsbDevices; return &c }(),
		OSServices:    defaultOSServicesConfig(),
		NetworkConfig: func() *types.NetworkConfig {
			c := &types.NetworkConfig{}
			_ = confparser.SetDefaultsAndValidate(c)
			return c
		}(),
		DefaultLogLevel:      "WARN",
		VideoQualityFactor:   1.0,
		VideoCodecPreference: "auto",
		MqttConfig: &MQTTConfig{
			Enabled:           false,
			Port:              1883,
			BaseTopic:         "jetkvm",
			EnableHADiscovery: false,
			EnableActions:     true,
			DebounceMs:        500,
		},
		WireguardConfig: defaultWireguardConfig(),

		UsbPointerType: usbgadget.PointerMouse,
		HdmiSwitch:     tesmart.DefaultConfig(),
	}
}

var (
	config     *Config
	configLock = &sync.Mutex{}
	// configRemoved stops saves after a factory reset removed the config.
	configRemoved bool
)

var (
	configSuccess = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "jetkvm_config_last_reload_successful",
			Help: "The last configuration load succeeded",
		},
	)
	configSuccessTime = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "jetkvm_config_last_reload_success_timestamp_seconds",
			Help: "Timestamp of last successful config load",
		},
	)
)

func LoadConfig() {
	configLock.Lock()
	defer configLock.Unlock()

	if config != nil {
		logger.Debug().Msg("config already loaded, skipping")
		return
	}

	// load the default config
	defaultConfig := getDefaultConfig()
	config = &defaultConfig

	file, err := os.Open(configPath)
	if err != nil {
		logger.Debug().Msg("default config file doesn't exist, using default")
		configSuccess.Set(1.0)
		configSuccessTime.SetToCurrentTime()
		return
	}
	defer file.Close()

	// load and merge the default config with the user config
	rawConfig, err := io.ReadAll(file)
	if err != nil {
		logger.Warn().Err(err).Msg("config file reading failed")
		configSuccess.Set(0.0)
		return
	}

	loadedConfig := defaultConfig
	if err := json.Unmarshal(rawConfig, &loadedConfig); err != nil {
		logger.Warn().Err(err).Msg("config file JSON parsing failed")
		configSuccess.Set(0.0)
		return
	}

	// merge the user config with the default config
	if loadedConfig.UsbConfig == nil {
		loadedConfig.UsbConfig = getDefaultConfig().UsbConfig
	}

	if !loadedConfig.UsbPointerType.Valid() {
		loadedConfig.UsbPointerType = usbgadget.PointerMouse
	}
	if loadedConfig.UsbDevices == nil {
		loadedConfig.UsbDevices = getDefaultConfig().UsbDevices
	} else {
		applyLegacyUSBDefaults(rawConfig, loadedConfig.UsbDevices)
	}

	if !loadedConfig.UsbDevices.Audio {
		loadedConfig.AudioEnabled = false
	}

	if loadedConfig.OSServices == nil {
		loadedConfig.OSServices = defaultOSServicesConfig()
	}

	if loadedConfig.NetworkConfig == nil {
		loadedConfig.NetworkConfig = getDefaultConfig().NetworkConfig
	}
	loadedConfig.NetworkConfig.Migrate()

	if loadedConfig.JigglerConfig == nil {
		loadedConfig.JigglerConfig = getDefaultConfig().JigglerConfig
	}

	if loadedConfig.MqttConfig == nil {
		loadedConfig.MqttConfig = getDefaultConfig().MqttConfig
	}
	if loadedConfig.HdmiSwitch == nil {
		loadedConfig.HdmiSwitch = getDefaultConfig().HdmiSwitch
	}
	// A persisted switch may carry zero-valued port/port_count. Normalize what
	// the poller and setters use so it always agrees with the configuration
	// getHdmiSwitchConfig reports back to the UI.
	tesmart.NormalizeConfig(loadedConfig.HdmiSwitch)

	if loadedConfig.WireguardConfig == nil {
		loadedConfig.WireguardConfig = defaultWireguardConfig()
	}

	if !slices.Contains(keyboard.Systems, loadedConfig.KeyboardTargetSystem) {
		loadedConfig.KeyboardTargetSystem = keyboard.SystemWindows
	}
	if _, err := keyboard.GetLayout(loadedConfig.KeyboardLayout, keyboard.SystemWindows); err != nil {
		loadedConfig.KeyboardLayout = "en-US"
	}

	// Until rolling logs land, do not persist verbose levels across reboots.
	loadedConfig.DefaultLogLevel = "WARN"

	// Migrate prior JetKVM defaults to the current native.DefaultEDID:
	//   - Toshiba TSB chip default (pre-JetKVM-v1 EDID, no CEA extension)
	//   - JetKVM v1 EDID without the 1280x720@120 DTD (the previous default that
	//     advertised only 1080p60 + 720p60 in the base block)
	//   - JetKVM v1 EDID with 720p120 in CTA extension only (NVIDIA didn't pick
	//     it up; superseded by base-block DTD1 = 720p120)
	//   - JetKVM v1 EDID with the manufacturer ID JET (the default until the ID
	//     became CID)
	const tsbDefaultEDID = "00ffffffffffff0052620188008888881c150103800000780a0dc9a05747982712484c00000001010101010101010101010101010101023a801871382d40582c4500c48e2100001e011d007251d01e206e285500c48e2100001e000000fc00543734392d6648443732300a20000000fd00147801ff1d000a202020202020017b"
	const jkvV1NoHighRefresh = "00ffffffffffff0028b4010001eeffc0302301038047287856ee91a3544c99260f5054000000d1c081c0318001010101010101010101023a801871382d40582c4500c48e2100001e011d007251d01e206e285500c48e2100001e000000fd00174c0f5111000a202020202020000000fc004a65744b564d2076310a202020011d020322d1431004012309070783010000e200cfe40d100401e305000065030c001000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000cf"
	const jkvV1CtaOnly120 = "00ffffffffffff0028b4010001eeffc0302301038047287856ee91a3544c99260f5054000000d1c081c0318001010101010101010101023a801871382d40582c4500c48e2100001e011d007251d01e206e285500c48e2100001e000000fd00174c0f5111000a202020202020000000fc004a65744b564d2076310a202020011d020322d1431004012309070783010000e200cfe40d100401e305000065030c001000773300a050d02b2030203500122c2100001a0000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000001c"
	const jkvV1Jet = "00ffffffffffff0028b4010001eeffc0302301038047287856ee91a3544c99260f5054000000d1c081c0318001010101010101010101023a801871382d40582c4500c48e2100001e773300a050d02b2030203500122c2100001a000000fd00174c0f5111000a202020202020000000fc004a65744b564d2076310a20202001d5020322d1431004012309070783010000e200cfe40d100401e305000065030c001000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000cf"
	if loadedConfig.EdidString == "" ||
		strings.EqualFold(loadedConfig.EdidString, tsbDefaultEDID) ||
		strings.EqualFold(loadedConfig.EdidString, jkvV1NoHighRefresh) ||
		strings.EqualFold(loadedConfig.EdidString, jkvV1CtaOnly120) ||
		strings.EqualFold(loadedConfig.EdidString, jkvV1Jet) {
		loadedConfig.EdidString = native.DefaultEDID
	}
	// The "Vertical 8:9" preset with the manufacturer ID JET becomes the
	// current preset.
	const jkv8x9Jet = "00ffffffffffff0028b404000101010101240104802f347856ee91a3544c99260f5054210800d1c0a9c081c081800101010101010101e73100a050a0295030203a00d20c1200001a023a801871382d40582c4500d20c1200001e000000fd00324b285f0f010a202020202000000000fc004a65744b564d203878390a2020011402031041419023097f0765030c001000011d007251d01e206e285500d20c1200001e000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000bb"
	if strings.EqualFold(loadedConfig.EdidString, jkv8x9Jet) {
		loadedConfig.EdidString = vertical8x9EDID
	}

	config = &loadedConfig

	logging.GetRootLogger().UpdateLogLevel(config.DefaultLogLevel)

	configSuccess.Set(1.0)
	configSuccessTime.SetToCurrentTime()

	logger.Info().Str("path", configPath).Msg("config loaded")
}

func applyLegacyUSBDefaults(rawConfig []byte, devices *usbgadget.Devices) {
	var payload struct {
		UsbDevices map[string]json.RawMessage `json:"usb_devices"`
	}

	if err := json.Unmarshal(rawConfig, &payload); err != nil || payload.UsbDevices == nil {
		return
	}

	if _, ok := payload.UsbDevices["audio"]; !ok {
		devices.Audio = defaultUsbDevices.Audio
	}
	// USB layouts saved before 0.5.12 have neither media device.
	if _, ok := payload.UsbDevices["camera"]; !ok {
		devices.Camera = false
	}
	if _, ok := payload.UsbDevices["microphone"]; !ok {
		devices.Microphone = false
	}
}

func SaveConfig() error {
	return saveConfig(configPath)
}

func SaveBackupConfig() error {
	return saveConfig(configPath + ".bak")
}

func saveConfig(path string) error {
	configLock.Lock()
	defer configLock.Unlock()

	return saveConfigLocked(path)
}

// saveConfigLocked writes the configuration to path. The caller holds
// configLock, which lets a caller that must persist a configuration before
// others can be saved keep whole-configuration saves from writing it in the
// meantime.
func saveConfigLocked(path string) error {
	if configRemoved {
		return errors.New("the config was removed by a factory reset")
	}

	logger.Trace().Str("path", path).Msg("Saving config")

	if err := writeConfigFile(path); err != nil {
		return err
	}

	logger.Info().Str("path", path).Msg("config saved")
	return nil
}

// writeConfigFile replaces the file in one step, so an exit or a power cut
// during a save leaves the old config or the new one.
func writeConfigFile(path string) error {
	tmp := path + ".tmp"
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("failed to create config file: %w", err)
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(config); err != nil {
		return fmt.Errorf("failed to encode config: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("failed to replace config: %w", err)
	}

	// The new config is in place, so a failure here is not a failed save.
	if err := syncDirectory(filepath.Dir(path)); err != nil {
		logger.Warn().Err(err).Str("path", path).Msg("failed to sync the config directory")
	}
	return nil
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// redactConfigForDiagnostics returns a copy of c without its secrets, for the
// diagnostics download. Everything is read from the copy, and nested settings
// that hold a secret are copied before it is removed, so c is not changed.
func redactConfigForDiagnostics(c *Config) Config {
	redacted := *c
	redacted.CloudToken = ""
	redacted.LocalAuthToken = ""
	redacted.HashedPassword = ""
	redacted.VNCPassword = ""
	redacted.GoogleIdentity = ""

	if redacted.MqttConfig != nil {
		mqttConfig := *redacted.MqttConfig
		mqttConfig.Password = ""
		redacted.MqttConfig = &mqttConfig
	}

	if redacted.WireguardConfig != nil {
		wireguardConfig := redacted.WireguardConfig.Masked()
		redacted.WireguardConfig = &wireguardConfig
	}

	redacted.NetworkConfig = redacted.NetworkConfig.Redacted()

	redacted.APIAccess.Tokens = slices.Clone(redacted.APIAccess.Tokens)
	for i := range redacted.APIAccess.Tokens {
		redacted.APIAccess.Tokens[i].Hash = ""
	}

	return redacted
}

func ensureConfigLoaded() {
	if config == nil {
		LoadConfig()
	}
}
