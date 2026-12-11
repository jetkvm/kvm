package kvm

import (
	"encoding/binary"
	"reflect"
	"testing"

	"github.com/jetkvm/kvm/internal/keyboard"
	"github.com/jetkvm/kvm/internal/osservices"
)

func typedWith(t *testing.T, char string) []keyboard.Stroke {
	t.Helper()
	layout, err := rpcGetKeyboardLayoutData()
	if err != nil {
		t.Fatal(err)
	}
	return layout.Chars[char]
}

func TestKeyboardTargetSystemPicksTheTable(t *testing.T) {
	previous := config
	t.Cleanup(func() { config = previous })
	defaults := getDefaultConfig()
	config = &defaults
	config.KeyboardLayout = "de-DE"

	windows := []keyboard.Stroke{{Key: "KeyQ", Modifiers: []string{"AltRight"}}}
	mac := []keyboard.Stroke{{Key: "KeyL", Modifiers: []string{"AltRight"}}}

	config.KeyboardTargetSystem = keyboard.SystemWindows
	if got := typedWith(t, "@"); !reflect.DeepEqual(got, windows) {
		t.Errorf("Windows: @ types %v, want %v", got, windows)
	}
	config.KeyboardTargetSystem = keyboard.SystemMacOS
	if got := typedWith(t, "@"); !reflect.DeepEqual(got, mac) {
		t.Errorf("macOS: @ types %v, want %v", got, mac)
	}
	if err := rpcSetKeyboardTargetSystem("amiga"); err == nil {
		t.Error("an unknown target system was accepted")
	}

	config.KeyboardTargetSystem = keyboard.SystemWindows
	s := testOSServices(t, osservices.Settings{ClipboardEnabled: true})
	capabilities := binary.LittleEndian.AppendUint32(nil, osservices.ClipboardFlagRead)
	capabilities = append(capabilities, byte(osservices.OSMacOS), 0, 0, 0)
	s.receive(t, osservices.ServiceClipboard, 1, capabilities)
	if got := typedWith(t, "@"); !reflect.DeepEqual(got, mac) {
		t.Errorf("OS Services reports macOS: @ types %v, want %v", got, mac)
	}
	if state := currentVideoState(); state.OSServices == nil || state.OSServices.OS != "macos" {
		t.Errorf("the video state does not report macOS: %+v", state.OSServices)
	}
}
