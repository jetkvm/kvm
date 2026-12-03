package usbgadget

import (
	"strings"
	"testing"

	"github.com/sourcegraph/tf-dag/dag"
)

func TestDiskDriveIsCreatedBeforeFunctionIsLinked(t *testing.T) {
	u := NewUsbGadget("test", &Devices{Keyboard: true, AbsoluteMouse: true, RelativeMouse: true, MassStorage: true}, &Config{}, nil)
	u.udc = "test.usb"
	if err := u.newUsbGadgetTransaction(true); err != nil {
		t.Fatal(err)
	}
	tx := u.tx
	tx.WriteGadgetConfig()
	if tx.reorderSymlinkChanges != nil {
		tx.addFileChange("gadget-finalize", *tx.reorderSymlinkChanges)
	}

	r := ChangeSetResolver{changeset: tx.c, g: &dag.AcyclicGraph{}, l: tx.log}
	changes, err := r.GetChanges()
	if err != nil {
		t.Fatal(err)
	}

	lunIndex, linkIndex := -1, -1
	for i, c := range changes {
		switch {
		case c.ExpectedState == FileStateDirectory && strings.HasSuffix(c.Path, "/functions/mass_storage.usb0/lun.1"):
			lunIndex = i
		case c.Key == "reorder-symlinks":
			linkIndex = i
		}
	}
	if lunIndex < 0 || linkIndex < 0 {
		t.Fatalf("expected the disk drive directory and the function links, got lun=%d links=%d", lunIndex, linkIndex)
	}
	if lunIndex > linkIndex {
		t.Fatalf("the function links at %d come before the disk drive directory at %d", linkIndex, lunIndex)
	}
}
