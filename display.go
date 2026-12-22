package kvm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jetkvm/kvm/internal/sync"

	"github.com/prometheus/common/version"
)

var (
	backlightLock      sync.Mutex
	backlightLevel     = -1
	backlightRefused   = -1
	backlightWokeAt    time.Time
	backlightTouched   bool
	backlightTouchedAt time.Time
	backlightWindows   displayWindows
)

const (
	backlightControlClass string = "/sys/class/backlight/backlight/brightness"
)

func switchToMainScreen() {
	if networkManager == nil {
		nativeInstance.SwitchToScreenIfDifferent("no_network_screen")
		return
	}

	if networkManager.IsUp() {
		nativeInstance.SwitchToScreenIfDifferent("home_screen")
	} else {
		nativeInstance.SwitchToScreenIfDifferent("no_network_screen")
	}
}

func updateDisplayUsbState() {
	if usbState == "configured" {
		nativeInstance.UpdateLabelIfChanged("usb_status_label", "Connected")
		_, _ = nativeInstance.UIObjAddState("usb_status_label", "LV_STATE_CHECKED")
	} else {
		nativeInstance.UpdateLabelIfChanged("usb_status_label", "Disconnected")
		_, _ = nativeInstance.UIObjClearState("usb_status_label", "LV_STATE_CHECKED")
	}
}

func updateDisplay() {
	if networkManager != nil {
		var ipv6String string
		ipv4String := networkManager.IPv4String()
		ipv6Addrs := networkManager.GetIPv6Addresses()
		ipv6Addrs = append(ipv6Addrs, networkManager.GetIPv6LinkLocalAddress())

		if len(ipv6Addrs) > 0 {
			ipv6String = strings.Join(ipv6Addrs, "\n")
		}

		nativeInstance.UpdateLabelAndChangeVisibility(
			"home_info_ipv4_addr",
			ipv4String,
		)

		nativeInstance.UpdateLabelAndChangeVisibility(
			"home_info_ipv6_addr",
			ipv6String,
		)
		nativeInstance.UpdateLabelIfChanged(
			"home_info_mac_addr",
			networkManager.MACString(),
		)
	}

	_, _ = nativeInstance.UIObjHide("menu_btn_network")
	_, _ = nativeInstance.UIObjHide("menu_btn_access")
	updateLocalAccessDisplayEntry()

	switch config.NetworkConfig.DHCPClient.String {
	case "jetdhcpc":
		nativeInstance.UpdateLabelIfChanged("dhcp_client_change_label", "Change to udhcpc")
	case "udhcpc":
		nativeInstance.UpdateLabelIfChanged("dhcp_client_change_label", "Change to JetKVM")
	}

	updateDisplayUsbState()

	if lastVideoState.Ready {
		nativeInstance.UpdateLabelIfChanged("hdmi_status_label", "Connected")
		_, _ = nativeInstance.UIObjAddState("hdmi_status_label", "LV_STATE_CHECKED")
	} else {
		nativeInstance.UpdateLabelIfChanged("hdmi_status_label", "Disconnected")
		_, _ = nativeInstance.UIObjClearState("hdmi_status_label", "LV_STATE_CHECKED")
	}
	nativeInstance.UpdateLabelIfChanged("cloud_status_label", fmt.Sprintf("%d active", actionSessions))

	if networkManager != nil && networkManager.IsUp() {
		nativeInstance.UISetVar("main_screen", "home_screen")
		nativeInstance.SwitchToScreenIf("home_screen", []string{"no_network_screen", "boot_screen"})
	} else {
		nativeInstance.UISetVar("main_screen", "no_network_screen")
		nativeInstance.SwitchToScreenIf("no_network_screen", []string{"home_screen", "boot_screen"})
	}

	if cloudConnectionState == CloudConnectionStateNotConfigured {
		_, _ = nativeInstance.UIObjHide("cloud_status_icon")
	} else {
		_, _ = nativeInstance.UIObjShow("cloud_status_icon")
	}

	switch cloudConnectionState {
	case CloudConnectionStateDisconnected:
		_, _ = nativeInstance.UIObjSetImageSrc("cloud_status_icon", "cloud_disconnected")
		stopCloudBlink()
	case CloudConnectionStateConnecting:
		_, _ = nativeInstance.UIObjSetImageSrc("cloud_status_icon", "cloud")
		restartCloudBlink()
	case CloudConnectionStateConnected:
		_, _ = nativeInstance.UIObjSetImageSrc("cloud_status_icon", "cloud")
		stopCloudBlink()
	}
}

const (
	cloudBlinkInterval = 2 * time.Second
	cloudBlinkDuration = 1 * time.Second
)

var (
	cloudBlinkTicker *time.Ticker
	cloudBlinkCancel context.CancelFunc
	cloudBlinkLock   = sync.Mutex{}
)

func doCloudBlink(ctx context.Context) {
	for range cloudBlinkTicker.C {
		if cloudConnectionState != CloudConnectionStateConnecting {
			continue
		}

		_, _ = nativeInstance.UIObjFadeOut("ui_Home_Header_Cloud_Status_Icon", uint32(cloudBlinkDuration.Milliseconds()))

		select {
		case <-ctx.Done():
			return
		case <-time.After(cloudBlinkDuration):
		}

		_, _ = nativeInstance.UIObjFadeIn("ui_Home_Header_Cloud_Status_Icon", uint32(cloudBlinkDuration.Milliseconds()))

		select {
		case <-ctx.Done():
			return
		case <-time.After(cloudBlinkDuration):
		}
	}
}

func restartCloudBlink() {
	stopCloudBlink()
	startCloudBlink()
}

func startCloudBlink() {
	cloudBlinkLock.Lock()
	defer cloudBlinkLock.Unlock()

	if cloudBlinkTicker == nil {
		cloudBlinkTicker = time.NewTicker(cloudBlinkInterval)
	} else {
		cloudBlinkTicker.Reset(cloudBlinkInterval)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cloudBlinkCancel = cancel

	go doCloudBlink(ctx)
}

func stopCloudBlink() {
	cloudBlinkLock.Lock()
	defer cloudBlinkLock.Unlock()

	if cloudBlinkCancel != nil {
		cloudBlinkCancel()
		cloudBlinkCancel = nil
	}

	if cloudBlinkTicker != nil {
		cloudBlinkTicker.Stop()
	}
}

var (
	displayInited     = false
	displayUpdateLock = sync.Mutex{}
	waitDisplayUpdate = sync.Mutex{}
)

func requestDisplayUpdate(shouldWakeDisplay bool, reason string) {
	displayUpdateLock.Lock()
	defer displayUpdateLock.Unlock()

	if !displayInited {
		displayLogger.Info().Msg("display not inited, skipping updates")
		return
	}
	go func() {
		if shouldWakeDisplay {
			noticeDisplay(reason)
		}
		displayLogger.Debug().Msg("display updating")
		// TODO: only run once regardless how many pending updates
		updateDisplay()
	}()
}

func waitCtrlAndRequestDisplayUpdate(shouldWakeDisplay bool, reason string) {
	waitDisplayUpdate.Lock()
	defer waitDisplayUpdate.Unlock()

	requestDisplayUpdate(shouldWakeDisplay, reason)
}

func updateStaticContents() {
	//contents that never change
	if networkManager != nil {
		nativeInstance.UpdateLabelIfChanged("home_info_mac_addr", networkManager.MACString())
	}

	// get cpu info
	if cpuInfo, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		// get the line starting with "Serial"
		for line := range strings.SplitSeq(string(cpuInfo), "\n") {
			if strings.HasPrefix(line, "Serial") {
				serial := strings.SplitN(line, ":", 2)[1]
				nativeInstance.UpdateLabelAndChangeVisibility("cpu_serial", strings.TrimSpace(serial))
				break
			}
		}
	}

	// get kernel version
	if kernelVersion, err := os.ReadFile("/proc/version"); err == nil {
		kernelVersion := strings.TrimPrefix(string(kernelVersion), "Linux version ")
		kernelVersion = strings.SplitN(kernelVersion, " ", 2)[0]
		nativeInstance.UpdateLabelAndChangeVisibility("kernel_version", kernelVersion)
	}

	nativeInstance.UpdateLabelAndChangeVisibility("build_branch", version.Branch)
	nativeInstance.UpdateLabelAndChangeVisibility("build_date", version.BuildDate)
	nativeInstance.UpdateLabelAndChangeVisibility("golang_version", version.GoVersion)

	nativeInstance.UpdateLabelAndChangeVisibility("device_id", GetDeviceID())
}

// configureDisplayOnNativeRestart is called when the native process restarts
// it ensures the display is configured correctly after the restart
func configureDisplayOnNativeRestart() {
	displayLogger.Info().Msg("native restarted, configuring display")
	updateStaticContents()
	requestDisplayUpdate(true, "native_restart")
}

// setDisplayBrightness sets /sys/class/backlight/backlight/brightness to alter
// the backlight brightness of the JetKVM hardware's display.
func setDisplayBrightness(brightness int, reason string) error {
	// NOTE: The actual maximum value for this is 255, but out-of-the-box, the value is set to 64.
	// The maximum set here is set to 100 to reduce the risk of drawing too much power (and besides, 255 is very bright!).
	if brightness > 100 || brightness < 0 {
		return errors.New("brightness value out of bounds, must be between 0 and 100")
	}

	// Check the display backlight class is available
	if _, err := os.Stat(backlightControlClass); errors.Is(err, os.ErrNotExist) {
		return errors.New("brightness value cannot be set, possibly not running on JetKVM hardware")
	}

	// Set the value
	bs := []byte(strconv.Itoa(brightness))
	err := os.WriteFile(backlightControlClass, bs, 0644)
	if err != nil {
		return err
	}

	displayLogger.Info().Int("brightness", brightness).Str("reason", reason).Msg("set brightness")
	return nil
}

var writeBacklight = setDisplayBrightness

var displayClockSynced = func() bool {
	return timeSync != nil && timeSync.IsSyncSuccess()
}

func backlightWindowsNow(now time.Time) (inDim, inOff bool) {
	if !displayClockSynced() {
		return false, false
	}
	return backlightWindows.at(now)
}

func updateBacklightLocked(now time.Time, reason string) {
	settings := BacklightSettings{
		MaxBrightness: config.DisplayMaxBrightness,
		DimAfter:      config.DisplayDimAfterSec,
		OffAfter:      config.DisplayOffAfterSec,
	}
	inDim, inOff := backlightWindowsNow(now)
	level := scheduledBrightness(settings, inDim, inOff, now.Sub(backlightWokeAt), backlightTouched, now.Sub(backlightTouchedAt))
	if level == backlightLevel {
		return
	}
	if err := writeBacklight(level, reason); err != nil {
		if backlightRefused != level {
			displayLogger.Warn().Err(err).Int("brightness", level).Msg("failed to set display brightness")
		}
		backlightRefused = level
		return
	}
	backlightLevel = level
	backlightRefused = -1
}

func wakeDisplay(reason string) {
	backlightLock.Lock()
	defer backlightLock.Unlock()

	now := time.Now()
	backlightWokeAt = now
	backlightTouchedAt = now
	backlightTouched = true
	updateBacklightLocked(now, reason)
}

func noticeDisplay(reason string) {
	backlightLock.Lock()
	defer backlightLock.Unlock()

	if backlightLevel == config.DisplayMaxBrightness {
		return
	}

	now := time.Now()
	if inDim, inOff := backlightWindowsNow(now); inDim || inOff {
		return
	}
	backlightWokeAt = now
	updateBacklightLocked(now, reason)
}

func setBacklightWindows(windows displayWindows) {
	backlightLock.Lock()
	defer backlightLock.Unlock()

	backlightWindows = windows
	updateBacklightLocked(time.Now(), "display_schedule_changed")
}

func startBacklight() {
	windows, err := config.DisplaySchedule.windows()
	if err != nil {
		displayLogger.Warn().Err(err).Msg("stored display schedule is not usable, no window is set")
	}

	backlightLock.Lock()
	backlightWindows = windows
	backlightWokeAt = time.Now()
	backlightLock.Unlock()

	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for now := range ticker.C {
			backlightLock.Lock()
			updateBacklightLocked(now, "backlight_timer")
			backlightLock.Unlock()
		}
	}()
}

func initDisplay() {
	go func() {
		displayLogger.Info().Msg("setting initial display contents")
		time.Sleep(500 * time.Millisecond)
		updateStaticContents()
		updateDisplayUsbState()
		displayInited = true
		displayLogger.Info().Msg("display inited")
		startBacklight()
		requestDisplayUpdate(true, "init_display")
	}()
}
