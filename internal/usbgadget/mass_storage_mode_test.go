package usbgadget

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lunItemKeys(u *UsbGadget) []string {
	keys := []string{}
	for _, item := range u.getOrderedConfigItems() {
		if len(item.item.path) == 3 && item.item.path[1] == "mass_storage.usb0" {
			keys = append(keys, item.key)
		}
	}
	return keys
}

func newLunTestGadget(t *testing.T) *UsbGadget {
	t.Helper()
	u := &UsbGadget{
		kvmGadgetPath: t.TempDir(),
		configMap:     deepCopyConfigMap(defaultGadgetConfig),
		log:           defaultLogger,
	}
	for _, key := range lunItemKeys(u) {
		lunPath, err := u.GetPath(key)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(lunPath, 0755); err != nil {
			t.Fatal(err)
		}
		for name, value := range u.configMap[key].attrs {
			if name == "file" {
				value = ""
			}
			if err := os.WriteFile(filepath.Join(lunPath, name), []byte(value+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return u
}

func pendingLunChanges(t *testing.T, u *UsbGadget) bool {
	t.Helper()
	tx := &UsbGadgetTransaction{c: &ChangeSet{}, log: defaultLogger}
	for _, key := range lunItemKeys(u) {
		lunPath, err := u.GetPath(key)
		if err != nil {
			t.Fatal(err)
		}
		tx.writeGadgetAttrs(lunPath, u.configMap[key].attrs, "mass_storage.usb0", nil)
	}
	pending, err := tx.HasPendingChanges()
	if err != nil {
		t.Fatal(err)
	}
	return pending
}

func TestMountOfEitherTypeLeavesGadgetUnchanged(t *testing.T) {
	u := newLunTestGadget(t)
	const image = "/userdata/jetkvm/images/a.img"
	for _, cdrom := range []bool{false, true, false, true} {
		if err := u.EjectMassStorageImage(); err != nil {
			t.Fatal(err)
		}
		if err := u.SetMassStorageImage(image, cdrom); err != nil {
			t.Fatal(err)
		}
		if pendingLunChanges(t, u) {
			t.Fatalf("a mount with cdrom=%v leaves a gadget change that needs a rebind", cdrom)
		}
		got, gotCdrom, err := u.GetMassStorageImage()
		if err != nil {
			t.Fatal(err)
		}
		if got != image || gotCdrom != cdrom {
			t.Fatalf("mounted with cdrom=%v, the gadget reports %q with cdrom=%v", cdrom, got, gotCdrom)
		}
		other, err := u.lunImage(massStorageDrive(!cdrom))
		if err != nil {
			t.Fatal(err)
		}
		if other != "" {
			t.Fatalf("mounted with cdrom=%v, the other drive holds %q", cdrom, other)
		}
	}
}

func TestMountWhileOtherDriveHoldsImageLeavesOneImage(t *testing.T) {
	const held, requested = "/userdata/jetkvm/images/held.img", "/userdata/jetkvm/images/requested.img"
	for _, cdrom := range []bool{false, true} {
		u := newLunTestGadget(t)
		if err := u.SetMassStorageImage(held, !cdrom); err != nil {
			t.Fatal(err)
		}
		if err := u.SetMassStorageImage(requested, cdrom); err != nil {
			t.Fatal(err)
		}
		other, err := u.lunImage(massStorageDrive(!cdrom))
		if err != nil {
			t.Fatal(err)
		}
		if other != "" {
			t.Fatalf("a mount with cdrom=%v leaves %q on the other drive", cdrom, other)
		}
		got, err := u.lunImage(massStorageDrive(cdrom))
		if err != nil {
			t.Fatal(err)
		}
		if got != requested {
			t.Fatalf("a mount with cdrom=%v puts %q on the requested drive", cdrom, got)
		}
	}
}

func TestEjectOnOneDriveLayoutClearsCDROMDrive(t *testing.T) {
	u := newLunTestGadget(t)
	lun1, err := u.GetPath(massStorageDisk)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(lun1); err != nil {
		t.Fatal(err)
	}
	lun0, err := u.lunFilePath(massStorageCDROM)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lun0, []byte("/userdata/jetkvm/images/a.iso\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := u.EjectMassStorageImage(); err != nil {
		t.Fatalf("an eject on the one-drive layout fails: %v", err)
	}
	got, err := u.lunImage(massStorageCDROM)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("after the eject the CD-ROM drive holds %q", got)
	}
}

func TestRestartOnOneDriveLayoutEjectsDiskImage(t *testing.T) {
	u := newLunTestGadget(t)
	const image = "/userdata/jetkvm/images/a.img"
	lun0, err := u.GetPath(massStorageCDROM)
	if err != nil {
		t.Fatal(err)
	}
	lun1, err := u.GetPath(massStorageDisk)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(lun1); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"file": image, "cdrom": "0"} {
		if err := os.WriteFile(filepath.Join(lun0, name), []byte(value+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	restarted := &UsbGadget{
		kvmGadgetPath: u.kvmGadgetPath,
		configMap:     deepCopyConfigMap(defaultGadgetConfig),
		log:           defaultLogger,
	}
	restarted.syncMassStorageImageFromKernel()

	got, err := restarted.lunImage(massStorageCDROM)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("the disk image of the one-drive layout stays open on the CD-ROM drive as %q", got)
	}
	if file := restarted.configMap[massStorageCDROM].attrs["file"]; strings.TrimSpace(file) != "" {
		t.Fatalf("the restart plans to keep %q on the CD-ROM drive", file)
	}
}

func TestRestartAdoptsImageOnDiskDrive(t *testing.T) {
	u := newLunTestGadget(t)
	const image = "/userdata/jetkvm/images/a.img"
	if err := u.SetMassStorageImage(image, false); err != nil {
		t.Fatal(err)
	}

	restarted := &UsbGadget{
		kvmGadgetPath: u.kvmGadgetPath,
		configMap:     deepCopyConfigMap(defaultGadgetConfig),
		log:           defaultLogger,
	}
	restarted.syncMassStorageImageFromKernel()

	if pendingLunChanges(t, restarted) {
		t.Fatal("a restart with a disk image mounted wants to change the drives, which needs a rebind")
	}
	got, cdrom, err := restarted.GetMassStorageImage()
	if err != nil {
		t.Fatal(err)
	}
	if got != image || cdrom {
		t.Fatalf("after the restart the gadget reports %q with cdrom=%v", got, cdrom)
	}
}
