package usbgadget

import (
	"os"
	"path/filepath"
	"testing"
)

// wakeup_on_write is optional in the kernel. Where it is missing the staged
// write can never succeed and Commit ignores the failure, so it must not count
// as a pending change or every start would rebind on such kernels.
func TestHasPendingChangesIgnoresMissingOptionalAttribute(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "protocol"), []byte("1"), 0644); err != nil {
		t.Fatal(err)
	}

	stage := func() *UsbGadgetTransaction {
		tx := &UsbGadgetTransaction{c: &ChangeSet{}, log: defaultLogger}
		tx.writeGadgetAttrs(dir, gadgetAttributes{"protocol": "1", "wakeup_on_write": "0"}, "keyboard", nil)
		return tx
	}

	pending, err := stage().HasPendingChanges()
	if err != nil {
		t.Fatal(err)
	}
	if pending {
		t.Fatal("a missing optional attribute was reported as a pending change")
	}

	// Present with another value it is a real change.
	if err := os.WriteFile(filepath.Join(dir, "wakeup_on_write"), []byte("1"), 0644); err != nil {
		t.Fatal(err)
	}
	pending, err = stage().HasPendingChanges()
	if err != nil {
		t.Fatal(err)
	}
	if !pending {
		t.Fatal("an optional attribute with the wrong value was not reported as pending")
	}
}

func TestAudioNameComparisonKeepsTheWriteNewline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		actual  string
		pending bool
	}{
		{"kernel readback", "USB Audio", false},
		{"readback with newline", "USB Audio\n", false},
		{"different name", "Old Name", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "function_name")
			if err := os.WriteFile(file, []byte(tc.actual), 0644); err != nil {
				t.Fatal(err)
			}
			tx := &UsbGadgetTransaction{c: &ChangeSet{}, log: defaultLogger}
			tx.mkdirAll("audio", dir, "audio function", nil)
			tx.writeGadgetAttrs(dir, gadgetAttributes{"function_name": "USB Audio\n"}, "audio", nil)
			pending, err := tx.HasPendingChanges()
			if err != nil {
				t.Fatal(err)
			}
			if pending != tc.pending {
				t.Fatalf("pending=%v, want %v", pending, tc.pending)
			}
			if !pending {
				return
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			written, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if string(written) != "USB Audio\n" {
				t.Fatalf("write lost its newline: %q", written)
			}
		})
	}
}
