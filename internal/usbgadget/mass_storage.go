package usbgadget

import (
	"cmp"
	"errors"
	"os"
	"path"
	"strings"
	"syscall"
)

var massStorageBaseConfig = gadgetConfigItem{
	order:      3000,
	device:     "mass_storage.usb0",
	path:       []string{"functions", "mass_storage.usb0"},
	configPath: []string{"mass_storage.usb0"},
	attrs: gadgetAttributes{
		// Never halt the bulk endpoints. Every halt call in f_mass_storage is
		// gated by this flag, and on this dwc3 the halt races the function's
		// disable path on disconnect and oopses in the kernel (#1360). With
		// stalls off the function pads with a zero-length packet instead.
		"stall": "0",
	},
	inEndpoints: 1,
}

const (
	massStorageCDROM = "mass_storage_cdrom"
	massStorageDisk  = "mass_storage_disk"
)

func massStorageDrive(cdrom bool) string {
	if cdrom {
		return massStorageCDROM
	}
	return massStorageDisk
}

func (u *UsbGadget) lunFilePath(drive string) (string, error) {
	lunPath, err := u.GetPath(drive)
	if err != nil {
		return "", err
	}
	return path.Join(lunPath, "file"), nil
}

func (u *UsbGadget) lunImage(drive string) (string, error) {
	filePath, err := u.lunFilePath(drive)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func (u *UsbGadget) GetMassStorageImage() (image string, cdrom bool, err error) {
	for _, cdrom := range []bool{true, false} {
		image, err := u.lunImage(massStorageDrive(cdrom))
		if err != nil || image != "" {
			return image, cdrom, err
		}
	}
	return "", false, nil
}

func (u *UsbGadget) setLunImageLocked(drive string, imagePath string) error {
	filePath, err := u.lunFilePath(drive)
	if err != nil {
		return err
	}
	imagePath = cmp.Or(imagePath, "\n")
	if err := os.WriteFile(filePath, []byte(imagePath), 0644); err != nil {
		return err
	}
	u.configMap[drive].attrs["file"] = imagePath
	return nil
}

func (u *UsbGadget) SetMassStorageImage(imagePath string, cdrom bool) error {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	if err := u.setLunImageLocked(massStorageDrive(!cdrom), ""); err != nil {
		return err
	}
	return u.setLunImageLocked(massStorageDrive(cdrom), imagePath)
}

func (u *UsbGadget) ejectLocked() error {
	return errors.Join(
		u.setLunImageLocked(massStorageCDROM, ""),
		u.setLunImageLocked(massStorageDisk, ""),
	)
}

func (u *UsbGadget) EjectMassStorageImage() error {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	return u.ejectLocked()
}

func (u *UsbGadget) forceEjectLocked() error {
	if err := u.ejectLocked(); !errors.Is(err, syscall.EBUSY) {
		return err
	}

	// A soft reconnect can leave the first SCSI INQUIRY stuck. Detach the
	// controller to release the host's medium lock, clear the image while
	// detached, then restore every USB function even if clearing fails.
	return u.withHIDRebind(func() error {
		u.ResetHIDFiles()
		if err := u.UnbindUDC(); err != nil {
			return errors.Join(err, u.rebindUsb(true))
		}
		err := u.ejectLocked()
		return errors.Join(err, u.rebindUsb(true))
	})
}

func (u *UsbGadget) ForceEjectMassStorageImage() error {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	return u.forceEjectLocked()
}

func (u *UsbGadget) lunHasDriveType(drive string) bool {
	lunPath, err := u.GetPath(drive)
	if err != nil {
		return false
	}
	for _, attr := range []string{"cdrom", "ro"} {
		data, err := os.ReadFile(path.Join(lunPath, attr))
		if err != nil || strings.TrimSpace(string(data)) != u.configMap[drive].attrs[attr] {
			return false
		}
	}
	return true
}

func (u *UsbGadget) ejectDriveLocked(drive string) error {
	err := u.setLunImageLocked(drive, "")
	if !errors.Is(err, syscall.EBUSY) {
		return err
	}
	return errors.Join(u.UnbindUDC(), u.setLunImageLocked(drive, ""))
}

func (u *UsbGadget) syncMassStorageImageFromKernel() {
	for _, drive := range []string{massStorageCDROM, massStorageDisk} {
		img, err := u.lunImage(drive)
		if err != nil || img == "" {
			continue
		}
		if strings.HasPrefix(img, "/dev/nbd") {
			if err := u.forceEjectLocked(); err != nil {
				u.log.Warn().Err(err).Str("image", img).Msg("failed to eject stale nbd-backed image at init")
			}
			continue
		}
		if !u.lunHasDriveType(drive) {
			if err := u.ejectDriveLocked(drive); err != nil {
				u.log.Warn().Err(err).Str("image", img).Str("drive", drive).Msg("failed to eject image from a drive of the other type")
			} else {
				u.log.Info().Str("image", img).Str("drive", drive).Msg("ejected image from a drive of the other type")
			}
			continue
		}
		u.configMap[drive].attrs["file"] = img
		u.log.Info().Str("image", img).Str("drive", drive).Msg("adopted already-mounted mass storage image from kernel")
	}
}

var massStorageCDROMConfig = gadgetConfigItem{
	order: 3001,
	path:  []string{"functions", "mass_storage.usb0", "lun.0"},
	attrs: gadgetAttributes{
		"cdrom":     "1",
		"ro":        "1",
		"removable": "1",
		"file":      "\n",
		// the additional whitespace is intentional to avoid the "JetKVM V irtual Media" string
		// https://github.com/jetkvm/rv1106-system/blob/778133a1c153041e73f7de86c9c434a2753ea65d/sysdrv/source/uboot/u-boot/drivers/usb/gadget/f_mass_storage.c#L2556
		// Vendor (8 chars), product (16 chars)
		"inquiry_string": "JetKVM  Virtual Media",
	},
}

var massStorageDiskConfig = gadgetConfigItem{
	order: 3002,
	path:  []string{"functions", "mass_storage.usb0", "lun.1"},
	attrs: gadgetAttributes{
		"cdrom":          "0",
		"ro":             "1",
		"removable":      "1",
		"file":           "\n",
		"inquiry_string": "JetKVM  Virtual Media",
	},
}
