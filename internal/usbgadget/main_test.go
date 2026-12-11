package usbgadget

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMain moves the handover file to a temporary folder. The tests can run
// on a device, and there they must not write the file of the firmware.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "usbgadget-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	hidHandoverPath = filepath.Join(dir, "hid-handover.json")
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
