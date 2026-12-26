package kvm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"

	"github.com/jetkvm/kvm/internal/hidrpc"
	"github.com/jetkvm/kvm/internal/keyboard"
	"github.com/jetkvm/kvm/internal/logging"
	"github.com/jetkvm/kvm/internal/osservices"
	"github.com/jetkvm/kvm/internal/usbgadget"
	"github.com/jetkvm/kvm/internal/utils"
)

type JSONRPCRequest struct {
	JSONRPC string         `json:"jsonrpc"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params,omitempty"`
	ID      any            `json:"id,omitempty"`
}

type JSONRPCResponse struct {
	JSONRPC string `json:"jsonrpc"`
	Result  any    `json:"result,omitempty"`
	Error   any    `json:"error,omitempty"`
	ID      any    `json:"id"`
}

type JSONRPCEvent struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type DisplayRotationSettings struct {
	Rotation string `json:"rotation"`
}

type BacklightSettings struct {
	MaxBrightness int `json:"max_brightness"`
	DimAfter      int `json:"dim_after"`
	OffAfter      int `json:"off_after"`
}

type AudioConfig struct {
	Enabled bool `json:"enabled"`
}

func writeJSONRPCResponse(response JSONRPCResponse, session *Session) {
	responseBytes, err := json.Marshal(response)
	if err != nil {
		jsonRpcLogger.Warn().Err(err).Msg("Error marshalling JSONRPC response")
		return
	}
	err = session.RPCChannel.SendText(string(responseBytes))
	if err != nil {
		jsonRpcLogger.Warn().Err(err).Msg("Error sending JSONRPC response")
		return
	}
}

func writeJSONRPCEvent(event string, params any, session *Session) {
	request := JSONRPCEvent{
		JSONRPC: "2.0",
		Method:  event,
		Params:  params,
	}
	requestBytes, err := json.Marshal(request)
	if err != nil {
		jsonRpcLogger.Warn().Err(err).Msg("Error marshalling JSONRPC event")
		return
	}
	if session == nil || session.RPCChannel == nil {
		jsonRpcLogger.Info().Msg("RPC channel not available")
		return
	}

	requestString := string(requestBytes)
	// Event payloads can hold secrets, such as the guest clipboard, so only
	// the event name is logged.
	scopedLogger := jsonRpcLogger.With().
		Str("event", event).
		Logger()

	scopedLogger.Trace().Msg("sending JSONRPC event")

	err = session.RPCChannel.SendText(requestString)
	if err != nil {
		scopedLogger.Warn().Err(err).Msg("error sending JSONRPC event")
		return
	}
}

func onRPCMessage(message webrtc.DataChannelMessage, session *Session) {
	var request JSONRPCRequest
	err := json.Unmarshal(message.Data, &request)
	if err != nil {
		jsonRpcLogger.Warn().
			Int("bytes", len(message.Data)).
			Err(err).
			Msg("Error unmarshalling JSONRPC request")

		errorResponse := JSONRPCResponse{
			JSONRPC: "2.0",
			Error: map[string]any{
				"code":    -32700,
				"message": "Parse error",
			},
			ID: 0,
		}
		writeJSONRPCResponse(errorResponse, session)
		return
	}

	// Params and results can hold secrets (passwords, private keys, proxy
	// credentials, clipboard text), so only the method and id are logged.
	scopedLogger := jsonRpcLogger.With().
		Str("method", request.Method).
		Interface("id", request.ID).Logger()

	scopedLogger.Trace().Msg("Received RPC request")
	t := time.Now()

	handler, ok := rpcHandlers[request.Method]
	if ok && rpcCountsAsLocalAuthActivity(request.Method) {
		session.recordLocalAuthActivity()
	}
	if !ok {
		errorResponse := JSONRPCResponse{
			JSONRPC: "2.0",
			Error: map[string]any{
				"code":    -32601,
				"message": "Method not found",
			},
			ID: request.ID,
		}
		writeJSONRPCResponse(errorResponse, session)
		return
	}

	var result any
	call := func() error {
		result, err = callRPCHandler(scopedLogger, handler, request.Params, session, nil)
		return err
	}
	if handler.Input {
		err = session.input(func() error {
			if rpcIsMouseMove(request.Method, request.Params) {
				recordHumanMouseMove()
			} else {
				recordHumanInput()
			}
			return call()
		})
	} else {
		err = call()
	}
	if errors.Is(err, errSessionInputRetired) {
		scopedLogger.Debug().Msg("dropped RPC input from a replaced or closed session")
		return
	}
	if err != nil {
		scopedLogger.Error().Err(err).Msg("Error calling RPC handler")
		errorResponse := JSONRPCResponse{
			JSONRPC: "2.0",
			Error: map[string]any{
				"code":    -32603,
				"message": "Internal error",
				"data":    err.Error(),
			},
			ID: request.ID,
		}
		writeJSONRPCResponse(errorResponse, session)
		return
	}

	scopedLogger.Trace().Dur("duration", time.Since(t)).Msg("RPC handler returned")

	response := JSONRPCResponse{
		JSONRPC: "2.0",
		Result:  result,
		ID:      request.ID,
	}
	writeJSONRPCResponse(response, session)
}

func rpcGetDeviceID() (string, error) {
	return GetDeviceID(), nil
}

func rpcReboot(force bool) error {
	logger.Info().Msg("Got reboot request via RPC")
	return hwReboot(force, nil, 0)
}

func rpcGetStreamQualityFactor() (float64, error) {
	return config.VideoQualityFactor, nil
}

func rpcSetStreamQualityFactor(factor float64) error {
	logger.Info().Float64("factor", factor).Msg("Setting stream quality factor")
	err := nativeInstance.VideoSetQualityFactor(factor)
	if err != nil {
		return err
	}

	config.VideoQualityFactor = factor
	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	return nil
}

func rpcGetSupportedVideoCodecs() []string {
	return []string{"h264", "h265"}
}

func rpcGetVideoCodecPreference() (string, error) {
	return config.VideoCodecPreference, nil
}

func rpcSetVideoCodecPreference(codec string) error {
	if codec != "auto" && codec != "h265" && codec != "h264" {
		return fmt.Errorf("invalid codec preference: %s (must be auto, h265, or h264)", codec)
	}
	logger.Info().Str("codec", codec).Msg("Setting video codec preference")
	config.VideoCodecPreference = codec
	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	return nil
}

func rpcGetAutoUpdateState() (bool, error) {
	return config.AutoUpdateEnabled, nil
}

func rpcSetAutoUpdateState(enabled bool) (bool, error) {
	config.AutoUpdateEnabled = enabled
	if err := SaveConfig(); err != nil {
		return config.AutoUpdateEnabled, fmt.Errorf("failed to save config: %w", err)
	}
	return enabled, nil
}

func rpcGetEDID() (string, error) {
	if !isHostDisplayAdvertised() {
		return configuredVideoEDID(), nil
	}

	resp, err := nativeInstance.VideoGetEDID()
	if err != nil {
		return "", err
	}
	return resp, nil
}

func rpcSetEDID(edid string) error {
	if isInternalDisabledEDID(edid) {
		return fmt.Errorf("invalid EDID")
	}

	if edid == "" {
		logger.Info().Msg("Restoring EDID to default")
	} else {
		logger.Info().Str("edid", edid).Msg("Setting EDID")
	}

	previousEDID := config.EdidString
	config.EdidString = edid

	if err := reapplyHostDisplayAdvertisement("set_edid"); err != nil {
		config.EdidString = previousEDID
		return err
	}

	// Save EDID to config, allowing it to be restored on reboot.
	if err := SaveConfig(); err != nil {
		config.EdidString = previousEDID
		_ = reapplyHostDisplayAdvertisement("set_edid_rollback")
		return fmt.Errorf("failed to save config: %w", err)
	}
	return nil
}

type rpcHostDisplayIdleModeResponse struct {
	Enabled bool `json:"enabled"`
}

func rpcGetHostDisplayIdleMode() rpcHostDisplayIdleModeResponse {
	return rpcHostDisplayIdleModeResponse{Enabled: config.HideDisplayWhenIdle}
}

func rpcSetHostDisplayIdleMode(enabled bool) error {
	previous := config.HideDisplayWhenIdle
	if previous == enabled {
		return nil
	}

	config.HideDisplayWhenIdle = enabled
	if err := applyHostDisplayAdvertisement("set_host_display_disable_when_idle"); err != nil {
		config.HideDisplayWhenIdle = previous
		return err
	}

	if err := SaveConfig(); err != nil {
		config.HideDisplayWhenIdle = previous
		_ = applyHostDisplayAdvertisement("set_host_display_disable_when_idle_rollback")
		return fmt.Errorf("failed to save config: %w", err)
	}

	return nil
}

func rpcGetVideoLogStatus() (string, error) {
	return nativeInstance.VideoLogStatus()
}

func rpcSetDisplayRotation(params DisplayRotationSettings) error {
	currentRotation := config.DisplayRotation
	if currentRotation == params.Rotation {
		return nil
	}

	err := config.SetDisplayRotation(params.Rotation)
	if err != nil {
		return err
	}

	_, err = nativeInstance.DisplaySetRotation(config.GetDisplayRotation())
	if err != nil {
		return err
	}

	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	return err
}

func rpcGetDisplayRotation() (*DisplayRotationSettings, error) {
	return &DisplayRotationSettings{
		Rotation: config.DisplayRotation,
	}, nil
}

func rpcSetBacklightSettings(params BacklightSettings) error {
	blConfig := params

	// NOTE: by default, the frontend limits the brightness to 64, as that's what the device originally shipped with.
	if blConfig.MaxBrightness > 255 || blConfig.MaxBrightness < 0 {
		return fmt.Errorf("maxBrightness must be between 0 and 255")
	}

	if blConfig.DimAfter < 0 {
		return fmt.Errorf("dimAfter must be a positive integer")
	}

	if blConfig.OffAfter < 0 {
		return fmt.Errorf("offAfter must be a positive integer")
	}

	config.DisplayMaxBrightness = blConfig.MaxBrightness
	config.DisplayDimAfterSec = blConfig.DimAfter
	config.DisplayOffAfterSec = blConfig.OffAfter

	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	logger.Info().Int("max_brightness", config.DisplayMaxBrightness).Int("dim_after", config.DisplayDimAfterSec).Int("off_after", config.DisplayOffAfterSec).Msg("rpc: display: settings applied")

	wakeDisplay("backlight_settings_changed")
	return nil
}

func rpcGetBacklightSettings() (*BacklightSettings, error) {
	return &BacklightSettings{
		MaxBrightness: config.DisplayMaxBrightness,
		DimAfter:      int(config.DisplayDimAfterSec),
		OffAfter:      int(config.DisplayOffAfterSec),
	}, nil
}

func rpcGetAudioConfig() (*AudioConfig, error) {
	return &AudioConfig{Enabled: effectiveAudioEnabled()}, nil
}

func rpcSetAudioConfig(params AudioConfig) error {
	enabled := params.Enabled
	if enabled && (config.UsbDevices == nil || !config.UsbDevices.Audio) {
		enabled = false
	}
	if config.AudioEnabled == enabled {
		return nil
	}
	config.AudioEnabled = enabled
	syncAudioCapture()
	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	return nil
}

var devModeFile = "/userdata/jetkvm/devmode.enable"

const (
	sshKeyDir  = "/userdata/dropbear/.ssh"
	sshKeyFile = "/userdata/dropbear/.ssh/authorized_keys"
)

type DevModeState struct {
	Enabled bool `json:"enabled"`
}

type SSHKeyState struct {
	SSHKey string `json:"sshKey"`
}

// rpcGetDeviceCapabilities lists the optional features this firmware supports.
// The UI hides the controls for a capability the device does not report.
// video_during_update: the video stream keeps running while an update
// downloads and installs; a device without it pauses video for the
// duration and the UI says so over the video.
// http_proxy, domain, mdns, ipv6: the network settings of the same names can
// be changed; the Network page hides those a device does not report.
// tls, local_loopback, log_level, tailscale: the HTTPS setting (Access page),
// the loopback-only setting and the default log level (Advanced page) and the
// Tailscale card (Network page), each shown only when reported.
// storage_download: the device can download an image from a URL into its
// storage (startStorageDownload); the mount page hides the control without it.
func rpcGetDeviceCapabilities() ([]string, error) {
	capabilities := []string{
		"shell", "extensions", "usb_serial", "custom_edid", "upload_channel", "video_during_update",
		"http_proxy", "domain", "mdns", "ipv6",
		"tls", "local_loopback", "log_level", "tailscale",
		"storage_download",
	}
	if osServices != nil {
		capabilities = append(capabilities, "os_services")
	}
	return capabilities, nil
}

// reportLocalVersionAndCapabilities sends the device's version and
// capabilities to a session whose RPC channel just opened. They do not change
// while the session runs; the UI waits for these events instead of asking.
func reportLocalVersionAndCapabilities(session *Session) {
	if version, err := rpcGetLocalVersion(); err != nil {
		jsonRpcLogger.Warn().Err(err).Msg("failed to read the local version for the localVersion event")
	} else {
		writeJSONRPCEvent("localVersion", version, session)
	}
	capabilities, _ := rpcGetDeviceCapabilities()
	writeJSONRPCEvent("deviceCapabilities", capabilities, session)
}

// videoPausedBy is the session whose UI asked for the video stream to stop,
// for example while its virtual media dialog is open, so a device that cannot
// encode video and serve an upload at the same time keeps the pipeline down.
// Only that session can resume; its disconnect releases the pause.
var (
	videoPauseMu           sync.Mutex
	videoPausedBy          *Session
	videoPauseForHiddenTab bool
)

func rpcSetVideoStreamPaused(session *Session, paused bool, hiddenTab bool) error {
	videoPauseMu.Lock()
	defer videoPauseMu.Unlock()
	if session == nil || session.isClosed() {
		return context.Canceled
	}
	if paused {
		videoPausedBy = session
		videoPauseForHiddenTab = hiddenTab
		if hiddenTab && vncVideoHeld.Load() {
			return nil
		}
		return nativeInstance.VideoStop()
	}
	if videoPausedBy != nil && videoPausedBy != session {
		return nil
	}
	videoPausedBy = nil
	// The resuming session may already have been replaced; video restarts for
	// the session that is current now, with its codec.
	if currentSession != nil {
		startNativeVideoLocked(currentSession)
	}
	return nil
}

func rpcGetDevModeState() (DevModeState, error) {
	devModeEnabled := false
	if _, err := os.Stat(devModeFile); err != nil {
		if !os.IsNotExist(err) {
			return DevModeState{}, fmt.Errorf("error checking dev mode file: %w", err)
		}
	} else {
		devModeEnabled = true
	}

	return DevModeState{
		Enabled: devModeEnabled,
	}, nil
}

func rpcSetDevModeState(enabled bool) error {
	if enabled {
		if _, err := os.Stat(devModeFile); os.IsNotExist(err) {
			if err := os.MkdirAll(filepath.Dir(devModeFile), 0755); err != nil {
				return fmt.Errorf("failed to create directory for devmode file: %w", err)
			}
			if err := os.WriteFile(devModeFile, []byte{}, 0644); err != nil {
				return fmt.Errorf("failed to create devmode file: %w", err)
			}
		} else {
			logger.Debug().Msg("dev mode already enabled")
			return nil
		}
	} else {
		if _, err := os.Stat(devModeFile); err == nil {
			if err := os.Remove(devModeFile); err != nil {
				return fmt.Errorf("failed to remove devmode file: %w", err)
			}
		} else if os.IsNotExist(err) {
			logger.Debug().Msg("dev mode already disabled")
			return nil
		} else {
			return fmt.Errorf("error checking dev mode file: %w", err)
		}
	}

	if err := exec.Command("dropbear.sh").Run(); err != nil {
		logger.Warn().Err(err).Msg("Failed to start/stop SSH")
		return fmt.Errorf("failed to start/stop SSH, you may need to reboot for changes to take effect")
	}

	return nil
}

func rpcGetSSHKeyState() (string, error) {
	keyData, err := os.ReadFile(sshKeyFile)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("error reading SSH key file: %w", err)
		}
	}
	return string(keyData), nil
}

func rpcSetSSHKeyState(sshKey string) error {
	if sshKey == "" {
		// Remove SSH key file if empty string is provided
		if err := os.Remove(sshKeyFile); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("failed to remove SSH key file: %w", err)
		}
		return nil
	}

	// Validate SSH key
	if err := utils.ValidateSSHKey(sshKey); err != nil {
		return err
	}

	// Create directory if it doesn't exist
	if err := os.MkdirAll(sshKeyDir, 0700); err != nil {
		return fmt.Errorf("failed to create SSH key directory: %w", err)
	}

	// Write SSH key to file
	if err := os.WriteFile(sshKeyFile, []byte(sshKey), 0600); err != nil {
		return fmt.Errorf("failed to write SSH key: %w", err)
	}

	return nil
}

func rpcGetTLSState() TLSState {
	return getTLSState()
}

func rpcSetTLSState(state TLSState) error {
	err := setTLSState(state)
	if err != nil {
		return fmt.Errorf("failed to set TLS state: %w", err)
	}

	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	return nil
}

func rpcRetryTailscaleCertificate() {
	tailscaleCert.ensure(true)
}

type RPCHandler struct {
	Func           any
	Params         []string
	OptionalParams []string
	Input          bool
	Role           APIRole
}

// call the handler but recover from a panic to ensure our RPC thread doesn't collapse on malformed calls
func callRPCHandler(logger zerolog.Logger, handler RPCHandler, params map[string]any, session *Session, token *APIToken) (result any, err error) {
	// Use defer to recover from a panic
	defer func() {
		if r := recover(); r != nil {
			// Convert the panic to an error
			if e, ok := r.(error); ok {
				err = e
			} else {
				err = fmt.Errorf("panic occurred: %v", r)
			}
		}
	}()

	// Call the handler
	result, err = riskyCallRPCHandler(logger, handler, params, session, token)
	return result, err // do not combine these two lines into one, as it breaks the above defer function's setting of err
}

func riskyCallRPCHandler(logger zerolog.Logger, handler RPCHandler, params map[string]any, session *Session, token *APIToken) (any, error) {
	handlerValue := reflect.ValueOf(handler.Func)
	handlerType := handlerValue.Type()

	if handlerType.Kind() != reflect.Func {
		return nil, errors.New("handler is not a function")
	}

	numParams := handlerType.NumIn()
	allParamNames := append(handler.Params, handler.OptionalParams...) //nolint:gocritic

	// A handler whose first parameters are *Session and *APIToken receives the
	// calling session and the calling token ahead of its named parameters.
	var callers []reflect.Value
	for _, caller := range []reflect.Value{reflect.ValueOf(session), reflect.ValueOf(token)} {
		if len(callers) < numParams && handlerType.In(len(callers)) == caller.Type() {
			callers = append(callers, caller)
		}
	}
	offset := len(callers)

	if len(allParamNames)+offset != numParams {
		err := fmt.Errorf("mismatch between handler parameters (%d) and defined parameter names (%d)", numParams-offset, len(allParamNames))
		logger.Error().Strs("paramNames", allParamNames).Err(err).Msg("Cannot call RPC handler")
		return nil, err
	}

	optionalSet := make(map[string]bool, len(handler.OptionalParams))
	for _, name := range handler.OptionalParams {
		optionalSet[name] = true
	}

	args := make([]reflect.Value, numParams)
	copy(args, callers)

	for i := offset; i < numParams; i++ {
		paramType := handlerType.In(i)
		paramName := allParamNames[i-offset]
		paramValue, ok := params[paramName]
		if !ok {
			if optionalSet[paramName] {
				args[i] = reflect.Zero(paramType)
				continue
			}
			err := fmt.Errorf("missing parameter: %s", paramName)
			logger.Error().Err(err).Msg("Cannot marshal arguments for RPC handler")
			return nil, err
		}

		convertedValue := reflect.ValueOf(paramValue)
		if !convertedValue.Type().ConvertibleTo(paramType) {
			if paramType.Kind() == reflect.Slice && (convertedValue.Kind() == reflect.Slice || convertedValue.Kind() == reflect.Array) {
				newSlice := reflect.MakeSlice(paramType, convertedValue.Len(), convertedValue.Len())
				for j := 0; j < convertedValue.Len(); j++ {
					elemValue := convertedValue.Index(j)
					if elemValue.Kind() == reflect.Interface {
						elemValue = elemValue.Elem()
					}
					if !elemValue.Type().ConvertibleTo(paramType.Elem()) {
						// Handle float64 to uint8 conversion
						if elemValue.Kind() == reflect.Float64 && paramType.Elem().Kind() == reflect.Uint8 {
							intValue := int(elemValue.Float())
							if intValue < 0 || intValue > 255 {
								return nil, fmt.Errorf("value out of range for uint8: %v for parameter %s", intValue, paramName)
							}
							newSlice.Index(j).SetUint(uint64(intValue))
						} else {
							fromType := elemValue.Type()
							toType := paramType.Elem()
							return nil, fmt.Errorf("invalid element type in slice for parameter %s: from %v to %v", paramName, fromType, toType)
						}
					} else {
						newSlice.Index(j).Set(elemValue.Convert(paramType.Elem()))
					}
				}
				args[i] = newSlice
			} else if paramType.Kind() == reflect.Struct && convertedValue.Kind() == reflect.Map {
				jsonData, err := json.Marshal(convertedValue.Interface())
				if err != nil {
					return nil, fmt.Errorf("failed to marshal map to JSON: %v for parameter %s", err, paramName)
				}

				newStruct := reflect.New(paramType).Interface()
				if err := json.Unmarshal(jsonData, newStruct); err != nil {
					return nil, fmt.Errorf("failed to unmarshal JSON into struct: %v for parameter %s", err, paramName)
				}
				args[i] = reflect.ValueOf(newStruct).Elem()
			} else {
				return nil, fmt.Errorf("invalid parameter type for: %s, type: %s", paramName, paramType.Kind())
			}
		} else {
			args[i] = convertedValue.Convert(paramType)
		}
	}

	logger.Trace().Msg("Calling RPC handler")
	results := handlerValue.Call(args)

	if len(results) == 0 {
		return nil, nil
	}

	if len(results) == 1 {
		if ok, err := asError(results[0]); ok {
			return nil, err
		}
		return results[0].Interface(), nil
	}

	if len(results) == 2 {
		if ok, err := asError(results[1]); ok {
			if err != nil {
				return nil, err
			}
		}
		return results[0].Interface(), nil
	}

	return nil, fmt.Errorf("too many return values from handler: %d", len(results))
}

func asError(value reflect.Value) (bool, error) {
	if value.Type().Implements(reflect.TypeOf((*error)(nil)).Elem()) {
		if value.IsNil() {
			return true, nil
		}
		return true, value.Interface().(error)
	}
	return false, nil
}

func rpcGetUsbEmulationState() (bool, error) {
	return gadget.IsUDCBound()
}

func rpcSetUsbEmulationState(enabled bool) error {
	setUSBEmulationDesired(enabled)
	return gadget.SetEmulationEnabled(enabled)
}

func rpcGetUsbConfig() (usbgadget.Config, error) {
	LoadConfig()
	return *config.UsbConfig, nil
}

func rpcSetUsbConfig(usbConfig usbgadget.Config) error {
	osServicesNoteKVMRestart()
	LoadConfig()
	config.UsbConfig = &usbConfig
	gadget.SetGadgetConfig(config.UsbConfig)
	return updateUsbRelatedConfig()
}

func rpcGetWakeOnLanDevices() ([]WakeOnLanDevice, error) {
	if config.WakeOnLanDevices == nil {
		return []WakeOnLanDevice{}, nil
	}
	return config.WakeOnLanDevices, nil
}

type SetWakeOnLanDevicesParams struct {
	Devices []WakeOnLanDevice `json:"devices"`
}

func rpcSetWakeOnLanDevices(params SetWakeOnLanDevicesParams) error {
	config.WakeOnLanDevices = params.Devices
	return SaveConfig()
}

// resetConfig resets the config file to defaults. Used internally by OTA updates and native events.
func resetConfig() error {
	defaultConfig := getDefaultConfig()
	config = &defaultConfig
	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to reset config: %w", err)
	}
	logger.Info().Msg("Configuration reset to default")
	return nil
}

// factoryResetPaths lists all user data paths that should be removed during a factory reset.
var factoryResetPaths = []string{
	configPath,
	configPath + ".tmp",
	configPath + ".bak",
	configPath + ".bak.tmp",
	imagesFolder,
	tlsStorePath,
	sshKeyDir,
	tailscaleStatePath,
	netbirdStatePath,
	serialSettingsPath,
	SerialCommandHistoryPath,
	failsafeDefaultLastCrashPath,
	osServicesKeyPath,
}

// removeUserData removes the paths and stops later saves of the config.
func removeUserData(paths []string) []error {
	configLock.Lock()
	defer configLock.Unlock()
	configRemoved = true
	var errs []error
	for _, path := range paths {
		if err := os.RemoveAll(path); err != nil {
			logger.Warn().Err(err).Str("path", path).Msg("failed to remove path during factory reset")
			errs = append(errs, err)
		}
	}
	return errs
}

func rpcFactoryReset() error {
	logger.Info().Msg("Factory reset initiated, removing all user data")

	if config.CloudToken != "" && config.CloudURL != "" {
		if err := deregisterDevice(); err != nil {
			logger.Warn().Err(err).Msg("failed to deregister device from cloud during factory reset")
		}
	}

	tailscaleMu.Lock()
	defer tailscaleMu.Unlock()
	if err := logoutTailscaleLocked(config.TailscaleControlURL); err != nil {
		logger.Warn().Err(err).Msg("failed to log out of tailscale during factory reset")
	}

	netbirdRegistrationMu.Lock()
	defer netbirdRegistrationMu.Unlock()
	netbirdMu.Lock()
	defer netbirdMu.Unlock()
	if err := logoutNetbirdLocked(config.NetbirdManagementURL); err != nil {
		logger.Warn().Err(err).Msg("failed to log out of netbird during factory reset")
	}

	errs := removeUserData(factoryResetPaths)

	if len(errs) > 0 {
		logger.Warn().Int("errors", len(errs)).Msg("factory reset completed with errors, rebooting anyway")
	} else {
		logger.Info().Msg("Factory reset complete, rebooting device")
	}

	// Reboot asynchronously to allow the RPC response to be sent first.
	go func() {
		time.Sleep(1 * time.Second)
		if err := hwReboot(true, nil, 0); err != nil {
			logger.Error().Err(err).Msg("failed to reboot after factory reset")
		}
	}()

	return nil
}

type DCPowerState struct {
	IsOn         bool    `json:"isOn"`
	Voltage      float64 `json:"voltage"`
	Current      float64 `json:"current"`
	Power        float64 `json:"power"`
	RestoreState int     `json:"restoreState"`
}

func rpcGetDCPowerState() (DCPowerState, error) {
	return getDCState(), nil
}

func rpcSetDCPowerState(enabled bool) error {
	logger.Info().Bool("enabled", enabled).Msg("Setting DC power state")
	err := setDCPowerState(enabled)
	if err != nil {
		return fmt.Errorf("failed to set DC power state: %w", err)
	}
	return nil
}

func rpcSetDCRestoreState(state int) error {
	logger.Info().Int("state", state).Msg("Setting DC restore state")
	err := setDCRestoreState(state)
	if err != nil {
		return fmt.Errorf("failed to set DC restore state: %w", err)
	}
	return nil
}

func rpcGetActiveExtension() (string, error) {
	return config.ActiveExtension, nil
}

// switchExtension hands the serial port to another extension. It holds
// serialSettingsMu so that a settings save can't restart network access
// half way through.
func switchExtension(extensionId string) error {
	serialSettingsMu.Lock()
	defer serialSettingsMu.Unlock()

	// Network clients must be gone before another extension takes the UART.
	if extensionId != "serial-console" {
		_ = unmountSerialConsole()
	}
	if err := extPort.activate(extensionId); err != nil {
		// activate puts the previous extension back when it can.
		if config.ActiveExtension == "serial-console" && extPort.active("serial-console") {
			_ = mountSerialConsoleLocked()
		}
		return fmt.Errorf("failed to open the serial port: %w", err)
	}
	config.ActiveExtension = extensionId
	// The port is the console's from here on whether or not the save
	// below works, so its network access starts now. Failures show up in
	// getSerialNetworkStatus; the extension itself still loads.
	if extensionId == "serial-console" {
		_ = mountSerialConsoleLocked()
	}
	if err := SaveConfig(); err != nil {
		return fmt.Errorf("switched extension, but failed to save config, so a restart will undo it: %w", err)
	}
	return nil
}

func rpcSetActiveExtension(extensionId string) error {
	if config.ActiveExtension == extensionId && extPort.active(extensionId) {
		return nil
	}
	if err := switchExtension(extensionId); err != nil {
		return err
	}

	// Re-publish MQTT HA Discovery for the new extension
	if mqttManager != nil {
		mqttManager.republishHADiscovery()
	}

	return nil
}

func rpcSetATXPowerAction(action string) error {
	logger.Debug().Str("action", action).Msg("Executing ATX power action")
	switch action {
	case "power-short":
		logger.Debug().Msg("Simulating short power button press")
		return pressATXPowerButton(200 * time.Millisecond)
	case "power-long":
		logger.Debug().Msg("Simulating long power button press")
		return pressATXPowerButton(5 * time.Second)
	case "reset":
		logger.Debug().Msg("Simulating reset button press")
		return pressATXResetButton(200 * time.Millisecond)
	default:
		return fmt.Errorf("invalid action: %s", action)
	}
}

type ATXState struct {
	Power      bool `json:"power"`
	HDD        bool `json:"hdd"`
	Responding bool `json:"responding"`
}

func rpcGetATXState() (ATXState, error) {
	return currentATXState(), nil
}

func rpcSendCustomCommand(command string) error {
	logger.Debug().Msg("JSONRPC: Sending custom serial command")
	err := sendCustomCommand(command)
	if err != nil {
		return fmt.Errorf("failed to send custom command in jsonrpc: %w", err)
	}
	return nil
}

func rpcGetSerialSettings() (SerialSettings, error) {
	return getSerialSettings(serialSettingsPath)
}

func rpcSetSerialSettings(settings SerialSettings) error {
	return setSerialSettings(settings)
}

const SerialCommandHistoryPath = "/userdata/serialCommandHistory.json"

func rpcGetSerialCommandHistory() ([]string, error) {
	items := []string{}

	file, err := os.Open(SerialCommandHistoryPath)
	if err != nil {
		logger.Debug().Msg("SerialCommandHistory file doesn't exist, using default")
		return items, nil
	}
	defer file.Close()

	// load and merge the default config with the user config
	var loadedItems []string
	if err := json.NewDecoder(file).Decode(&loadedItems); err != nil {
		logger.Warn().Err(err).Msg("SerialCommandHistory file JSON parsing failed")
		return items, nil
	}

	return loadedItems, nil
}

func rpcSetSerialCommandHistory(commandHistory []string) error {
	logger.Trace().Str("path", SerialCommandHistoryPath).Msg("Saving serial command history")

	file, err := os.Create(SerialCommandHistoryPath)
	if err != nil {
		return fmt.Errorf("failed to create SerialCommandHistory file: %w", err)
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(commandHistory); err != nil {
		return fmt.Errorf("failed to encode SerialCommandHistory: %w", err)
	}

	return nil
}

func rpcDeleteSerialCommandHistory() error {
	logger.Trace().Str("path", SerialCommandHistoryPath).Msg("Deleting serial command history")
	empty := []string{}

	file, err := os.Create(SerialCommandHistoryPath)
	if err != nil {
		return fmt.Errorf("failed to create SerialCommandHistory file: %w", err)
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(empty); err != nil {
		return fmt.Errorf("failed to encode SerialCommandHistory: %w", err)
	}

	return nil
}

func rpcSetTerminalPaused(terminalPaused bool) error {
	setTerminalPaused(terminalPaused)
	return nil
}

func rpcGetUsbDevices() (usbgadget.Devices, error) {
	return *config.UsbDevices, nil
}

func updateUsbRelatedConfig() error {
	if err := updateUsbGadgetOnly(); err != nil {
		return fmt.Errorf("failed to write gadget config: %w", err)
	}
	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	return nil
}

type usbDeviceSet struct {
	usbgadget.Devices
	OSServices *bool `json:"os_services,omitempty"`
}

func (s usbDeviceSet) osServices() bool {
	if s.OSServices != nil {
		return *s.OSServices
	}
	return osServicesEnabled()
}

type usbDeviceCheck struct {
	Fits  bool                       `json:"fits"`
	Fixes [][]usbgadget.DeviceChange `json:"fixes"`
}

func rpcCheckUsbDevices(set usbDeviceSet, keep []string) usbDeviceCheck {
	if gadget.CheckDeviceSet(set.Devices, set.osServices()) == nil {
		return usbDeviceCheck{Fits: true, Fixes: [][]usbgadget.DeviceChange{}}
	}
	return usbDeviceCheck{Fixes: gadget.DeviceSetFixes(set.Devices, set.osServices(), keep)}
}

func applyUsbDevices(devices usbgadget.Devices) error {
	if devices.Camera {
		camera.clearFault()
	}
	osServicesNoteKVMRestart()
	if !devices.Audio {
		config.AudioEnabled = false
	}
	config.UsbDevices = &devices
	if !effectiveAudioEnabled() {
		stopAudio()
	}
	gadget.SetGadgetDevices(effectiveUsbDevices())
	return updateUsbRelatedConfig()
}

var usbDevicesMu sync.Mutex

func rpcSetUsbDevices(set usbDeviceSet) error {
	usbDevicesMu.Lock()
	defer usbDevicesMu.Unlock()
	if set.osServices() != osServicesEnabled() {
		s, err := requireOSServices()
		if err != nil {
			return err
		}
		return s.switchWithUsbDevices(set.osServices(), set.Devices)
	}
	if err := gadget.CheckDeviceSet(set.Devices, set.osServices()); err != nil {
		return err
	}
	return applyUsbDevices(set.Devices)
}

func rpcGetUsbPointerType() (usbgadget.PointerType, error) {
	return config.UsbPointerType, nil
}

func rpcSetUsbPointerType(pointerType string) error {
	t := usbgadget.PointerType(pointerType)
	if !t.Valid() {
		return errors.New("type must be mouse, pen or touch")
	}
	usbDevicesMu.Lock()
	defer usbDevicesMu.Unlock()
	devices := *config.UsbDevices
	devices.AbsoluteMouse = true
	if err := gadget.CheckDeviceSet(devices, osServicesEnabled()); err != nil {
		return err
	}
	previousType, previousDevices := config.UsbPointerType, *config.UsbDevices
	config.UsbPointerType = t
	err := applyUsbDevices(devices)
	// UpdateGadgetConfig logs a failure and returns nil.
	if err == nil && gadget.ActivePointerType() != t {
		err = errors.New("failed to change the USB pointer type")
	}
	if err != nil {
		config.UsbPointerType = previousType
		return errors.Join(err, applyUsbDevices(previousDevices))
	}
	return nil
}

func rpcSetCloudUrl(apiUrl string, appUrl string) error {
	localAccessMu.Lock()
	defer localAccessMu.Unlock()
	currentCloudURL := config.CloudURL
	if currentCloudURL != apiUrl {
		if err := keepRemoteWayIn(remoteWayCloud); err != nil {
			return err
		}
	}
	config.CloudURL = apiUrl
	config.CloudAppURL = appUrl

	if currentCloudURL != apiUrl {
		disconnectCloud(fmt.Errorf("cloud url changed from %s to %s", currentCloudURL, apiUrl))
		setCloudConnectionState(CloudConnectionStateDisconnected)
	}

	if publicIPState != nil {
		publicIPState.SetCloudflareEndpoint(apiUrl)
	}

	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	return nil
}

func rpcGetKeyboardLayout() (string, error) {
	return config.KeyboardLayout, nil
}

func keyboardTargetSystem() string {
	if target := osServicesClipboardOS(); target != osservices.OSUnknown {
		return target.String()
	}
	return config.KeyboardTargetSystem
}

func currentKeyboardLayout() (*keyboard.Layout, error) {
	return keyboard.GetLayout(config.KeyboardLayout, keyboardTargetSystem())
}

func rpcGetKeyboardLayoutData() (*keyboard.Layout, error) {
	return currentKeyboardLayout()
}

func rpcGetKeyboardTargetSystem() (string, error) {
	return config.KeyboardTargetSystem, nil
}

func rpcSetKeyboardTargetSystem(system string) error {
	if !slices.Contains(keyboard.Systems, system) {
		return fmt.Errorf("unknown target system %q", system)
	}
	previous := config.KeyboardTargetSystem
	config.KeyboardTargetSystem = system
	if err := SaveConfig(); err != nil {
		config.KeyboardTargetSystem = previous
		return fmt.Errorf("failed to save config: %w", err)
	}
	return nil
}

func rpcSetKeyboardLayout(layout string) error {
	if _, err := keyboard.GetLayout(layout, keyboard.SystemWindows); err != nil {
		return err
	}
	config.KeyboardLayout = layout
	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	return nil
}

func getKeyboardMacros() (any, error) {
	macros := make([]KeyboardMacro, len(config.KeyboardMacros))
	copy(macros, config.KeyboardMacros)

	return macros, nil
}

type KeyboardMacrosParams struct {
	Macros []any `json:"macros"`
}

func setKeyboardMacros(params KeyboardMacrosParams) (any, error) {
	if params.Macros == nil {
		return nil, fmt.Errorf("missing or invalid macros parameter")
	}

	newMacros := make([]KeyboardMacro, 0, len(params.Macros))

	for i, item := range params.Macros {
		macroMap, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid macro at index %d", i)
		}

		id, _ := macroMap["id"].(string)
		if id == "" {
			id = fmt.Sprintf("macro-%d", time.Now().UnixNano())
		}

		name, _ := macroMap["name"].(string)

		sortOrder := i + 1
		if sortOrderFloat, ok := macroMap["sortOrder"].(float64); ok {
			sortOrder = int(sortOrderFloat)
		}

		steps := []KeyboardMacroStep{}
		if stepsArray, ok := macroMap["steps"].([]any); ok {
			for _, stepItem := range stepsArray {
				stepMap, ok := stepItem.(map[string]any)
				if !ok {
					continue
				}

				step := KeyboardMacroStep{}

				if keysArray, ok := stepMap["keys"].([]any); ok {
					for _, k := range keysArray {
						if keyStr, ok := k.(string); ok {
							step.Keys = append(step.Keys, keyStr)
						}
					}
				}

				if modsArray, ok := stepMap["modifiers"].([]any); ok {
					for _, m := range modsArray {
						if modStr, ok := m.(string); ok {
							step.Modifiers = append(step.Modifiers, modStr)
						}
					}
				}

				if delay, ok := stepMap["delay"].(float64); ok {
					step.Delay = int(delay)
				}

				steps = append(steps, step)
			}
		}

		macro := KeyboardMacro{
			ID:        id,
			Name:      name,
			Steps:     steps,
			SortOrder: sortOrder,
		}

		var stored []KeyboardMacroStep
		for _, old := range config.KeyboardMacros {
			if old.ID == id {
				stored = old.Steps
			}
		}
		if err := macro.Validate(stored); err != nil {
			return nil, fmt.Errorf("invalid macro at index %d: %w", i, err)
		}

		newMacros = append(newMacros, macro)
	}

	// IDs that disappear in this edit lose their Home Assistant buttons.
	kept := make(map[string]bool, len(newMacros))
	for _, macro := range newMacros {
		kept[macro.ID] = true
	}
	var removed []string
	for _, macro := range config.KeyboardMacros {
		if !kept[macro.ID] {
			removed = append(removed, macro.ID)
		}
	}

	config.KeyboardMacros = newMacros

	if err := SaveConfig(); err != nil {
		return nil, err
	}

	// Keep the Home Assistant macro buttons in sync with the stored macros
	if mqttManager != nil {
		mqttManager.republishHADiscovery()
		mqttManager.removeMacroDiscovery(removed)
	}

	return nil, nil
}

func rpcGetLocalLoopbackOnly() (bool, error) {
	return config.LocalLoopbackOnly, nil
}

func rpcSetLocalLoopbackOnly(enabled bool) error {
	localAccessMu.Lock()
	defer localAccessMu.Unlock()

	// Check if the setting is actually changing
	if config.LocalLoopbackOnly == enabled {
		return nil
	}
	if enabled && config.LocalAccessDisabled {
		return errLocalAccessOff
	}

	// Update the setting
	config.LocalLoopbackOnly = enabled
	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	return nil
}

var validLogLevels = map[string]bool{
	"TRACE": true,
	"DEBUG": true,
	"INFO":  true,
	"WARN":  true,
	"ERROR": true,
}

const testLogProbeMessage = "JSON-RPC test log probe"

func rpcGetDefaultLogLevel() (string, error) {
	return config.DefaultLogLevel, nil
}

func rpcSetDefaultLogLevel(level string) error {
	if !validLogLevels[level] {
		return fmt.Errorf("invalid log level: %s", level)
	}

	if config.DefaultLogLevel == level {
		return nil
	}

	config.DefaultLogLevel = level
	if err := SaveConfig(); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	logging.GetRootLogger().UpdateLogLevel(level)

	return nil
}

func rpcEmitTestLog(level string) error {
	if !validLogLevels[level] {
		return fmt.Errorf("invalid log level: %s", level)
	}

	testLogger := logging.GetSubsystemLogger("testlog")

	switch level {
	case "TRACE":
		testLogger.Trace().Msg(testLogProbeMessage)
	case "DEBUG":
		testLogger.Debug().Msg(testLogProbeMessage)
	case "INFO":
		testLogger.Info().Msg(testLogProbeMessage)
	case "WARN":
		testLogger.Warn().Msg(testLogProbeMessage)
	case "ERROR":
		testLogger.Error().Msg(testLogProbeMessage)
	}

	return nil
}

type keyboardMacroRun struct {
	ctx     context.Context
	cancel  context.CancelFunc
	allowed func() error
	id      byte
	session *Session
}

var (
	keyboardMacroLock    sync.Mutex
	keyboardMacroCurrent *keyboardMacroRun

	keyboardMacroExec sync.Mutex

	keyboardAdmission atomic.Uint64
)

// cancelKeyboardMacro cancels the registered keyboard macro, running or
// waiting to run.
func cancelKeyboardMacro() {
	keyboardMacroLock.Lock()
	defer keyboardMacroLock.Unlock()
	keyboardAdmission.Add(1)

	if keyboardMacroCurrent != nil {
		keyboardMacroCurrent.cancel()
		logger.Info().Msg("canceled keyboard macro")
		keyboardMacroCurrent = nil
	}
}

func registerKeyboardMacro(session *Session, id byte, admission uint64) *keyboardMacroRun {
	keyboardMacroLock.Lock()
	defer keyboardMacroLock.Unlock()

	if keyboardAdmission.Load() != admission || (session != nil && !session.acceptsInput()) {
		return nil
	}
	if keyboardMacroCurrent != nil {
		keyboardMacroCurrent.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	keyboardMacroCurrent = &keyboardMacroRun{ctx: ctx, cancel: cancel, id: id, session: session}
	return keyboardMacroCurrent
}

func tryRegisterKeyboardMacro() *keyboardMacroRun {
	keyboardMacroLock.Lock()
	defer keyboardMacroLock.Unlock()

	if keyboardMacroCurrent != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	keyboardMacroCurrent = &keyboardMacroRun{ctx: ctx, cancel: cancel}
	return keyboardMacroCurrent
}

func (r *keyboardMacroRun) finish() {
	keyboardMacroLock.Lock()
	if keyboardMacroCurrent == r {
		keyboardMacroCurrent = nil
	}
	keyboardMacroLock.Unlock()
	r.cancel()
}

func (r *keyboardMacroRun) report(state bool) {
	target := r.session
	if target == nil {
		target = activeSession()
	}
	if target != nil {
		target.reportHidRPCKeyboardMacroState(hidrpc.KeyboardMacroState{State: state, Run: r.id})
	}
}

func (r *keyboardMacroRun) execute(session *Session, macro []hidrpc.KeyboardMacroStep) error {
	return r.hold(func() error {
		return rpcDoExecuteKeyboardMacro(r.ctx, session, macro, r.allowed)
	})
}

func (r *keyboardMacroRun) hold(work func() error) error {
	defer r.finish()

	keyboardMacroExec.Lock()
	defer keyboardMacroExec.Unlock()

	if err := r.ctx.Err(); err != nil {
		r.report(false)
		return err
	}

	r.report(true)
	defer r.report(false)
	return work()
}

func rpcExecuteKeyboardMacro(session *Session, run byte, macro []hidrpc.KeyboardMacroStep, admission uint64) error {
	r := registerKeyboardMacro(session, run, admission)
	if r == nil {
		if session != nil && !session.acceptsInput() {
			return errSessionInputRetired
		}
		(&keyboardMacroRun{id: run, session: session}).report(false)
		return nil
	}
	return r.execute(session, macro)
}

func rpcTypeText(session *Session, request hidrpc.TypeText, admission uint64) error {
	if session != nil && !session.acceptsInput() {
		return errSessionInputRetired
	}
	layout, err := currentKeyboardLayout()
	if err != nil {
		return err
	}
	keyboardMacroExec.Lock()
	defer keyboardMacroExec.Unlock()
	admitted := func() error {
		if keyboardAdmission.Load() != admission {
			return context.Canceled
		}
		return nil
	}
	if admitted() != nil {
		return nil
	}
	steps := layout.TextSteps(request.Text, gadget.GetKeysDownState().Modifier, int(request.Delay))
	err = rpcDoExecuteKeyboardMacro(context.Background(), session, steps, admitted)
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// rpcRunKeyboardMacro runs a stored macro by ID or case-insensitive name, the
// way the MQTT command does, and returns when it has finished.
func rpcRunKeyboardMacro(session *Session, token *APIToken, macro string) error {
	stored, ok := findKeyboardMacro(strings.TrimSpace(macro))
	if !ok {
		return fmt.Errorf("unknown keyboard macro: %s", macro)
	}
	steps, err := macroHIDSteps(stored.Steps)
	if err != nil {
		return err
	}
	if token != nil {
		if apiErr := apiInputError(token); apiErr != nil {
			return apiErr
		}
		reportAPIActivity(token, "Ran a keyboard macro", nil, false)
		return executeTokenKeyboardMacro(token, steps)
	}
	recordHumanInput()
	return rpcExecuteKeyboardMacro(session, 0, steps, keyboardAdmission.Load())
}

func rpcCancelKeyboardMacro() {
	cancelKeyboardMacro()
}

var keyboardClearStateKeys = make([]byte, hidrpc.HidKeyBufferSize)

func isClearKeyStep(step hidrpc.KeyboardMacroStep) bool {
	return step.Modifier == 0 && bytes.Equal(step.Keys, keyboardClearStateKeys)
}

func rpcDoExecuteKeyboardMacro(ctx context.Context, session *Session, macro []hidrpc.KeyboardMacroStep, allowed func() error) error {
	logger.Debug().Interface("macro", macro).Msg("Executing keyboard macro")

	for i, step := range macro {
		if allowed != nil {
			if err := allowed(); err != nil {
				if i > 0 {
					_ = session.input(func() error { return rpcKeyboardReport(0, keyboardClearStateKeys) })
				}
				return err
			}
		}
		delay := time.Duration(step.Delay) * time.Millisecond

		err := session.input(func() error {
			if err := rpcKeyboardReport(step.Modifier, step.Keys); err != nil {
				return err
			}
			// notify the device that the keyboard state is being cleared
			if isClearKeyStep(step) {
				gadget.UpdateKeysDown(0, keyboardClearStateKeys)
			}
			return nil
		})
		if errors.Is(err, errSessionInputRetired) {
			return err
		}
		if err != nil {
			logger.Warn().Err(err).Msg("failed to execute keyboard macro")
			return err
		}

		// Use context-aware sleep that can be cancelled
		select {
		case <-time.After(delay):
			// Sleep completed normally
		case <-ctx.Done():
			// make sure keyboard state is reset
			err := session.input(func() error { return rpcKeyboardReport(0, keyboardClearStateKeys) })
			if err != nil && !errors.Is(err, errSessionInputRetired) {
				logger.Warn().Err(err).Msg("failed to reset keyboard state")
			}

			logger.Debug().Int("step", i).Msg("Keyboard macro cancelled during sleep")
			return ctx.Err()
		}
	}

	return nil
}

var rpcHandlers = map[string]RPCHandler{
	"reboot":                     {Func: rpcReboot, Params: []string{"force"}},
	"getDeviceID":                {Func: rpcGetDeviceID, Role: APIRoleView},
	"getDeviceCapabilities":      {Func: rpcGetDeviceCapabilities, Role: APIRoleView},
	"deregisterDevice":           {Func: rpcDeregisterDevice},
	"getCloudState":              {Func: rpcGetCloudState},
	"getNetworkState":            {Func: rpcGetNetworkState},
	"getNetworkSettings":         {Func: rpcGetNetworkSettings},
	"setNetworkSettings":         {Func: rpcSetNetworkSettings, Params: []string{"settings"}},
	"renewDHCPLease":             {Func: rpcRenewDHCPLease},
	"getKeyboardLedState":        {Func: rpcGetKeyboardLedState, Role: APIRoleView},
	"getKeyDownState":            {Func: rpcGetKeysDownState, Role: APIRoleView},
	"keyboardReport":             {Func: rpcKeyboardReport, Params: []string{"modifier", "keys"}, Input: true, Role: APIRoleControl},
	"keypressReport":             {Func: rpcKeypressReport, Params: []string{"key", "press"}, Input: true, Role: APIRoleControl},
	"absMouseReport":             {Func: rpcAbsMouseReport, Params: []string{"x", "y", "buttons"}, Input: true, Role: APIRoleControl},
	"relMouseReport":             {Func: rpcRelMouseReport, Params: []string{"dx", "dy", "buttons"}, Input: true, Role: APIRoleControl},
	"wheelReport":                {Func: rpcWheelReport, Params: []string{"wheelY", "wheelX"}, Input: true, Role: APIRoleControl},
	"wakeHost":                   {Func: rpcWakeHost, Input: true, Role: APIRoleControl},
	"getVideoState":              {Func: rpcGetVideoState, Role: APIRoleView},
	"getOsServicesSettings":      {Func: rpcGetOsServicesSettings},
	"setOsServicesSettings":      {Func: rpcSetOsServicesSettings, Params: []string{"settings"}},
	"setVideoSchedule":           {Func: rpcSetVideoSchedule, Params: []string{"periodUs", "shiftUs"}, Role: APIRoleWebUI},
	"guestClipboardGet":          {Func: rpcGuestClipboardGet, Role: APIRoleControl},
	"guestClipboardSet":          {Func: rpcGuestClipboardSet, Params: []string{"text"}, Role: APIRoleControl},
	"guestFileDrop":              {Func: rpcGuestFileDrop, Params: []string{"drop"}},
	"guestUpdateStart":           {Func: rpcGuestUpdateStart},
	"mountBuiltinInstaller":      {Func: rpcMountBuiltinInstaller, Role: APIRoleControl},
	"unmountImage":               {Func: rpcUnmountImage, Role: APIRoleControl},
	"setJigglerState":            {Func: rpcSetJigglerState, Params: []string{"enabled"}, Role: APIRoleControl},
	"getJigglerState":            {Func: rpcGetJigglerState, Role: APIRoleView},
	"getLocalAuthSessionTimeout": {Func: rpcGetLocalAuthSessionTimeout},
	"setLocalAuthSessionTimeout": {Func: rpcSetLocalAuthSessionTimeout, Params: []string{"timeoutMinutes"}},
	"setJigglerConfig":           {Func: rpcSetJigglerConfig, Params: []string{"jigglerConfig"}},
	"getJigglerConfig":           {Func: rpcGetJigglerConfig},
	"getTimezones":               {Func: rpcGetTimezones},
	"sendWOLMagicPacket":         {Func: rpcSendWOLMagicPacket, Params: []string{"macAddress"}, OptionalParams: []string{"broadcastIP"}, Role: APIRoleControl},
	"getStreamQualityFactor":     {Func: rpcGetStreamQualityFactor},
	"setStreamQualityFactor":     {Func: rpcSetStreamQualityFactor, Params: []string{"factor"}},
	"getSupportedVideoCodecs":    {Func: rpcGetSupportedVideoCodecs},
	"getVideoCodecPreference":    {Func: rpcGetVideoCodecPreference},
	"setVideoCodecPreference":    {Func: rpcSetVideoCodecPreference, Params: []string{"codec"}},
	"getAutoUpdateState":         {Func: rpcGetAutoUpdateState},
	"setAutoUpdateState":         {Func: rpcSetAutoUpdateState, Params: []string{"enabled"}},
	"getEDID":                    {Func: rpcGetEDID},
	"setEDID":                    {Func: rpcSetEDID, Params: []string{"edid"}},
	"getEDIDPresets":             {Func: rpcGetEDIDPresets},
	"getHostDisplayIdleMode":     {Func: rpcGetHostDisplayIdleMode},
	"setHostDisplayIdleMode":     {Func: rpcSetHostDisplayIdleMode, Params: []string{"enabled"}},
	"getVideoLogStatus":          {Func: rpcGetVideoLogStatus},
	"getVideoSleepMode":          {Func: rpcGetVideoSleepMode},
	"setVideoSleepMode":          {Func: rpcSetVideoSleepMode, Params: []string{"duration"}},
	"setVideoStreamPaused":       {Func: rpcSetVideoStreamPaused, Params: []string{"paused", "hiddenTab"}, Role: APIRoleWebUI},
	"getDevChannelState":         {Func: rpcGetDevChannelState},
	"setDevChannelState":         {Func: rpcSetDevChannelState, Params: []string{"enabled"}},
	"getLocalVersion":            {Func: rpcGetLocalVersion, Role: APIRoleView},
	"getUpdateStatus":            {Func: rpcGetUpdateStatus},
	"checkUpdateComponents":      {Func: rpcCheckUpdateComponents, Params: []string{"params", "includePreRelease"}},
	"tryUpdate":                  {Func: rpcTryUpdate},
	"tryUpdateComponents":        {Func: rpcTryUpdateComponents, Params: []string{"params", "includePreRelease", "resetConfig"}},
	"getDevModeState":            {Func: rpcGetDevModeState},
	"setDevModeState":            {Func: rpcSetDevModeState, Params: []string{"enabled"}, Role: APIRoleWebUI},
	"getSSHKeyState":             {Func: rpcGetSSHKeyState},
	"setSSHKeyState":             {Func: rpcSetSSHKeyState, Params: []string{"sshKey"}, Role: APIRoleWebUI},
	"getTLSState":                {Func: rpcGetTLSState},
	"setTLSState":                {Func: rpcSetTLSState, Params: []string{"state"}},
	"retryTailscaleCertificate":  {Func: rpcRetryTailscaleCertificate},
	"getUsbEmulationState":       {Func: rpcGetUsbEmulationState, Role: APIRoleView},
	"setUsbEmulationState":       {Func: rpcSetUsbEmulationState, Params: []string{"enabled"}},
	"getUsbConfig":               {Func: rpcGetUsbConfig},
	"setUsbConfig":               {Func: rpcSetUsbConfig, Params: []string{"usbConfig"}},
	"getVirtualMediaState":       {Func: rpcGetVirtualMediaState, Role: APIRoleView},
	"getStorageSpace":            {Func: rpcGetStorageSpace, Role: APIRoleView},
	"mountWithHTTP":              {Func: rpcMountWithHTTP, Params: []string{"url", "mode"}, Role: APIRoleControl},
	"mountWithStorage":           {Func: rpcMountWithStorage, Params: []string{"filename", "mode"}, Role: APIRoleControl},
	"listStorageFiles":           {Func: rpcListStorageFiles, Role: APIRoleView},
	"deleteStorageFile":          {Func: rpcDeleteStorageFile, Params: []string{"filename"}},
	"startStorageFileUpload":     {Func: rpcStartStorageFileUpload, Params: []string{"filename", "size"}},
	"startStorageDownload":       {Func: rpcStartStorageDownload, Params: []string{"url", "filename"}, Role: APIRoleControl},
	"getStorageDownloadState":    {Func: rpcGetStorageDownloadState, Role: APIRoleView},
	"cancelStorageDownload":      {Func: rpcCancelStorageDownload, Role: APIRoleControl},
	"getWakeOnLanDevices":        {Func: rpcGetWakeOnLanDevices, Role: APIRoleControl},
	"setWakeOnLanDevices":        {Func: rpcSetWakeOnLanDevices, Params: []string{"params"}},
	"factoryReset":               {Func: rpcFactoryReset},
	"setDisplayRotation":         {Func: rpcSetDisplayRotation, Params: []string{"params"}},
	"getDisplayRotation":         {Func: rpcGetDisplayRotation},
	"setBacklightSettings":       {Func: rpcSetBacklightSettings, Params: []string{"params"}},
	"getBacklightSettings":       {Func: rpcGetBacklightSettings},
	"setDisplaySchedule":         {Func: rpcSetDisplaySchedule, Params: []string{"params"}},
	"getDisplaySchedule":         {Func: rpcGetDisplaySchedule},
	"setAudioConfig":             {Func: rpcSetAudioConfig, Params: []string{"params"}},
	"getAudioConfig":             {Func: rpcGetAudioConfig},
	"getDCPowerState":            {Func: rpcGetDCPowerState, Role: APIRoleView},
	"setDCPowerState":            {Func: rpcSetDCPowerState, Params: []string{"enabled"}, Role: APIRoleControl},
	"setDCRestoreState":          {Func: rpcSetDCRestoreState, Params: []string{"state"}},
	"getActiveExtension":         {Func: rpcGetActiveExtension, Role: APIRoleView},
	"setActiveExtension":         {Func: rpcSetActiveExtension, Params: []string{"extensionId"}},
	"getATXState":                {Func: rpcGetATXState, Role: APIRoleView},
	"setATXPowerAction":          {Func: rpcSetATXPowerAction, Params: []string{"action"}, Role: APIRoleControl},
	"getSerialSettings":          {Func: rpcGetSerialSettings},
	"setSerialSettings":          {Func: rpcSetSerialSettings, Params: []string{"settings"}},
	"getSerialNetworkStatus":     {Func: rpcGetSerialNetworkStatus},
	"sendCustomCommand":          {Func: rpcSendCustomCommand, Params: []string{"command"}},
	"getSerialCommandHistory":    {Func: rpcGetSerialCommandHistory},
	"setSerialCommandHistory":    {Func: rpcSetSerialCommandHistory, Params: []string{"commandHistory"}},
	"deleteSerialCommandHistory": {Func: rpcDeleteSerialCommandHistory},
	"setTerminalPaused":          {Func: rpcSetTerminalPaused, Params: []string{"terminalPaused"}},
	"getUsbDevices":              {Func: rpcGetUsbDevices},
	"setUsbDevices":              {Func: rpcSetUsbDevices, Params: []string{"devices"}},
	"getUsbPointerType":          {Func: rpcGetUsbPointerType},
	"setUsbPointerType":          {Func: rpcSetUsbPointerType, Params: []string{"type"}},
	"checkUsbDevices":            {Func: rpcCheckUsbDevices, Params: []string{"devices"}, OptionalParams: []string{"keep"}},
	"getCameraState":             {Func: rpcGetCameraState},
	"getMicrophoneState":         {Func: rpcGetMicrophoneState},
	"setCloudUrl":                {Func: rpcSetCloudUrl, Params: []string{"apiUrl", "appUrl"}},
	"startCloudAdoption":         {Func: rpcStartCloudAdoption, Role: APIRoleWebUI},
	"getKeyboardLayout":          {Func: rpcGetKeyboardLayout, Role: APIRoleView},
	"setKeyboardLayout":          {Func: rpcSetKeyboardLayout, Params: []string{"layout"}},
	"getKeyboardLayouts":         {Func: keyboard.Layouts, Role: APIRoleView},
	"getKeyboardLayoutData":      {Func: rpcGetKeyboardLayoutData, Role: APIRoleView},
	"getKeyboardTargetSystem":    {Func: rpcGetKeyboardTargetSystem, Role: APIRoleView},
	"setKeyboardTargetSystem":    {Func: rpcSetKeyboardTargetSystem, Params: []string{"system"}},
	"getKeyboardMacros":          {Func: getKeyboardMacros, Role: APIRoleControl},
	"setKeyboardMacros":          {Func: setKeyboardMacros, Params: []string{"params"}},
	"runKeyboardMacro":           {Func: rpcRunKeyboardMacro, Params: []string{"macro"}, Role: APIRoleControl},
	"getLocalLoopbackOnly":       {Func: rpcGetLocalLoopbackOnly},
	"setLocalLoopbackOnly":       {Func: rpcSetLocalLoopbackOnly, Params: []string{"enabled"}},
	"getLocalAccess":             {Func: rpcGetLocalAccess, Role: APIRoleWebUI},
	"setLocalAccess":             {Func: rpcSetLocalAccess, Params: []string{"enabled"}, Role: APIRoleWebUI},
	"getExtraHostnames":          {Func: rpcGetExtraHostnames},
	"setExtraHostnames":          {Func: rpcSetExtraHostnames, Params: []string{"hostnames"}},
	"getDefaultLogLevel":         {Func: rpcGetDefaultLogLevel},
	"setDefaultLogLevel":         {Func: rpcSetDefaultLogLevel, Params: []string{"level"}},
	"emitTestLog":                {Func: rpcEmitTestLog, Params: []string{"level"}, Role: APIRoleWebUI},
	"getPublicIPAddresses":       {Func: rpcGetPublicIPAddresses, Params: []string{"refresh"}},
	"getTailscaleStatus":         {Func: rpcGetTailscaleStatus},
	"getVNCState":                {Func: rpcGetVNCState},
	"setVNCEnabled":              {Func: rpcSetVNCEnabled, Params: []string{"enabled"}},
	"setVNCPassword":             {Func: rpcSetVNCPassword, Params: []string{"password"}, Role: APIRoleWebUI},
	"setTailscaleEnabled":        {Func: rpcSetTailscaleEnabled, Params: []string{"enabled"}},
	"setTailscaleExitNode":       {Func: rpcSetTailscaleExitNode, Params: []string{"enabled"}},
	"loginTailscale":             {Func: rpcLoginTailscale, Params: []string{"authKey"}},
	"logoutTailscale":            {Func: rpcLogoutTailscale},
	"switchTailscaleToBuiltin":   {Func: rpcSwitchTailscaleToBuiltin},
	"setTailscaleControlURL":     {Func: rpcSetTailscaleControlURL, Params: []string{"controlURL"}},
	"getNetbirdStatus":           {Func: rpcGetNetbirdStatus},
	"setNetbirdEnabled":          {Func: rpcSetNetbirdEnabled, Params: []string{"enabled"}},
	"loginNetbird":               {Func: rpcLoginNetbird, Params: []string{"setupKey"}},
	"logoutNetbird":              {Func: rpcLogoutNetbird},
	"setNetbirdManagementURL":    {Func: rpcSetNetbirdManagementURL, Params: []string{"managementURL"}},
	"getMqttSettings":            {Func: rpcGetMqttSettings},
	"setMqttSettings":            {Func: rpcSetMqttSettings, Params: []string{"settings"}},
	"getMqttStatus":              {Func: rpcGetMqttStatus},
	"testMqttConnection":         {Func: rpcTestMqttConnection, Params: []string{"settings"}},
	"getApiAccess":               {Func: rpcGetAPIAccess, Role: APIRoleWebUI},
	"setApiAccessEnabled":        {Func: rpcSetAPIAccessEnabled, Params: []string{"enabled"}, Role: APIRoleWebUI},
	"setPersonControl":           {Func: rpcSetPersonControl, Params: []string{"held"}, Role: APIRoleWebUI},
	"createApiToken":             {Func: rpcCreateAPIToken, Params: []string{"name", "role", "client"}, OptionalParams: []string{"expiresInDays"}, Role: APIRoleWebUI},
	"revokeApiToken":             {Func: rpcRevokeAPIToken, Params: []string{"id"}, Role: APIRoleWebUI},
	"getWireguardSettings":       {Func: rpcGetWireguardSettings},
	"setWireguardSettings":       {Func: rpcSetWireguardSettings, Params: []string{"settings"}},
	"generateWireguardKey":       {Func: rpcGenerateWireguardKey},
	"getWireguardStatus":         {Func: rpcGetWireguardStatus},
	"parseWireguardConfig":       {Func: rpcParseWireguardConfig, Params: []string{"text"}},
}
