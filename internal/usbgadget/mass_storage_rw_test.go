package usbgadget

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newDiskDriveGadget makes lun.0 and lun.1 as plain files; disk overrides
// the live attributes of lun.1.
func newDiskDriveGadget(t *testing.T, disk map[string]string) (*UsbGadget, string) {
	t.Helper()
	dir := t.TempDir()
	luns := filepath.Join(dir, "functions", "mass_storage.usb0")
	for lun, attrs := range map[string]map[string]string{
		"lun.0": {"file": "", "cdrom": "1", "ro": "1"},
		"lun.1": {"file": "", "cdrom": "0", "ro": "1"},
	} {
		if err := os.MkdirAll(filepath.Join(luns, lun), 0755); err != nil {
			t.Fatal(err)
		}
		for name, v := range attrs {
			if lun == "lun.1" && disk[name] != "" {
				v = disk[name]
			}
			if err := os.WriteFile(filepath.Join(luns, lun, name), []byte(v+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	u := &UsbGadget{kvmGadgetPath: dir, configMap: deepCopyConfigMap(defaultGadgetConfig), log: defaultLogger}
	return u, filepath.Join(luns, "lun.1")
}

func attr(t *testing.T, lun, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(lun, name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func TestDiskImageMountsReadWrite(t *testing.T) {
	u, lun1 := newDiskDriveGadget(t, map[string]string{"file": "/images/old.img"})
	if err := u.SetMassStorageDiskImage("/images/disk.img", false); err != nil {
		t.Fatal(err)
	}
	if attr(t, lun1, "ro") != "0" || attr(t, lun1, "file") != "/images/disk.img" {
		t.Errorf("ro=%q file=%q", attr(t, lun1, "ro"), attr(t, lun1, "file"))
	}
	// A plain disk mount, as for a URL image, is read-only again.
	if err := u.SetMassStorageImage("/dev/nbd0", false); err != nil {
		t.Fatal(err)
	}
	if attr(t, lun1, "ro") != "1" {
		t.Error("a plain disk mount left the drive writable")
	}
}

// The kernel refuses ro with an image open, so ro must be written to the
// empty drive before the image. A failing ro write must leave it empty.
func TestDiskImageWritesReadOnlyBeforeFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores the file mode this test relies on")
	}
	u, lun1 := newDiskDriveGadget(t, nil)
	if err := os.Chmod(filepath.Join(lun1, "ro"), 0444); err != nil {
		t.Fatal(err)
	}
	if err := u.SetMassStorageDiskImage("/images/disk.img", false); err == nil {
		t.Fatal("the ro write did not fail")
	}
	if got := attr(t, lun1, "file"); got != "" {
		t.Errorf("the image %q was set before ro", got)
	}
}

func TestRestartAdoptsReadWriteDiskImage(t *testing.T) {
	u, lun1 := newDiskDriveGadget(t, map[string]string{"file": "/images/disk.img", "ro": "0"})
	u.syncMassStorageImageFromKernel()
	if attr(t, lun1, "file") != "/images/disk.img" {
		t.Fatal("the read-write image was ejected instead of adopted")
	}
	if got := u.configMap[massStorageDisk].attrs["ro"]; got != "0" {
		t.Errorf("adopted ro = %q, want 0", got)
	}
}
