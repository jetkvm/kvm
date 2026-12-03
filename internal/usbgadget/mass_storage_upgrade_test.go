package usbgadget

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sourcegraph/tf-dag/dag"
)

func newTempTreeGadget(t *testing.T) *UsbGadget {
	t.Helper()
	u := NewUsbGadget("test", &Devices{Keyboard: true, AbsoluteMouse: true, RelativeMouse: true, MassStorage: true}, &Config{}, nil)
	u.udc = "test.usb"
	u.kvmGadgetPath = filepath.Join(t.TempDir(), "jetkvm")
	u.configC1Path = path.Join(u.kvmGadgetPath, "configs/c.1")
	return u
}

func stageGadgetConfig(t *testing.T, u *UsbGadget) *UsbGadgetTransaction {
	t.Helper()
	u.tx = nil
	if err := u.newUsbGadgetTransaction(true); err != nil {
		t.Fatal(err)
	}
	tx := u.tx
	tx.CreateConfigPath()
	tx.WriteGadgetConfig()
	if tx.reorderSymlinkChanges != nil {
		tx.addFileChange("gadget-finalize", *tx.reorderSymlinkChanges)
	}
	return tx
}

func TestRestartOnOneDriveLayoutUnlinksFunctionBeforeAddingDiskDrive(t *testing.T) {
	u := newTempTreeGadget(t)
	if err := stageGadgetConfig(t, u).c.Apply(); err != nil {
		t.Fatal(err)
	}
	lun1, err := u.GetPath(massStorageDisk)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(lun1); err != nil {
		t.Fatal(err)
	}

	tx := stageGadgetConfig(t, u)
	r := ChangeSetResolver{changeset: tx.c, g: &dag.AcyclicGraph{}, l: tx.log}
	changes, err := r.GetChanges()
	if err != nil {
		t.Fatal(err)
	}

	unlinkIndex, lunIndex := -1, -1
	for i, c := range changes {
		if c.Action() == FileChangeResolvedActionDoNothing {
			continue
		}
		switch {
		case c.ExpectedState == FileStateAbsent && strings.HasSuffix(c.Path, "/configs/c.1/mass_storage.usb0"):
			unlinkIndex = i
		case c.ExpectedState == FileStateDirectory && c.Path == lun1:
			lunIndex = i
		}
	}
	if lunIndex < 0 {
		t.Fatal("the restart does not create the disk drive")
	}
	if unlinkIndex < 0 || unlinkIndex > lunIndex {
		t.Fatalf("the restart creates the disk drive at %d while the function is still linked (unlink at %d)", lunIndex, unlinkIndex)
	}
}
