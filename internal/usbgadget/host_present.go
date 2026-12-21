package usbgadget

import (
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
)

var (
	extconClassPath = "/sys/class/extcon"

	extconCacheMu    sync.Mutex
	extconCachedBase string
	extconCachedPath string
)

func readSysfsSmall(filePath string, buf []byte) (int, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return 0, err
	}
	n, err := f.Read(buf)
	_ = f.Close()
	if err != nil && err != io.EOF {
		return 0, err
	}
	return n, nil
}

func (u *UsbGadget) IsUsbHostPresent() (present bool, known bool) {
	statePath := findUsbPhyExtconStatePath()
	if statePath == "" {
		return false, false
	}

	var buf [256]byte
	n, err := readSysfsSmall(statePath, buf[:])
	if err != nil {
		// Invalidate cache in case the sysfs node moved or vanished.
		extconCacheMu.Lock()
		if extconCachedPath == statePath {
			extconCachedBase = ""
			extconCachedPath = ""
		}
		extconCacheMu.Unlock()
		return false, false
	}

	return extconHostState(string(buf[:n]))
}

func extconHostState(payload string) (hostPresent bool, known bool) {
	var sawHostCable, sawNonDataCable bool
	for line := range strings.SplitSeq(payload, "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		enabled, err := strconv.Atoi(strings.TrimSpace(val))
		if err != nil {
			continue
		}
		switch key {
		case "USB-HOST", "SDP", "CDP":
			sawHostCable = true
			if enabled != 0 {
				return true, true
			}
		case "DCP", "SLOW-CHARGER", "USB_VBUS_EN":
			if enabled != 0 {
				sawNonDataCable = true
			}
		}
	}
	if sawHostCable || sawNonDataCable {
		return false, true
	}
	return false, false
}

func findUsbPhyExtconStatePath() string {
	base := extconClassPath
	extconCacheMu.Lock()
	if extconCachedBase == base && extconCachedPath != "" {
		p := extconCachedPath
		extconCacheMu.Unlock()
		return p
	}
	extconCacheMu.Unlock()

	entries, err := os.ReadDir(base)
	if err != nil {
		return ""
	}
	var nameBuf [128]byte
	for _, entry := range entries {
		n, err := readSysfsSmall(path.Join(base, entry.Name(), "name"), nameBuf[:])
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(nameBuf[:n]))
		if strings.Contains(name, "usb") && strings.Contains(name, "phy") {
			statePath := path.Join(base, entry.Name(), "state")
			extconCacheMu.Lock()
			extconCachedBase = base
			extconCachedPath = statePath
			extconCacheMu.Unlock()
			return statePath
		}
	}
	return ""
}
