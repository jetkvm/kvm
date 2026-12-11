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
	in: []endpointUse{endpointData},
}

func (u *UsbGadget) lunFilePath() (string, error) {
	lunPath, err := u.GetPath("mass_storage_lun0")
	if err != nil {
		return "", err
	}
	return path.Join(lunPath, "file"), nil
}

func (u *UsbGadget) GetMassStorageImage() (string, error) {
	filePath, err := u.lunFilePath()
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func (u *UsbGadget) setMassStorageImageLocked(imagePath string) error {
	filePath, err := u.lunFilePath()
	if err != nil {
		return err
	}
	imagePath = cmp.Or(imagePath, "\n")
	if err := os.WriteFile(filePath, []byte(imagePath), 0644); err != nil {
		return err
	}
	u.configMap["mass_storage_lun0"].attrs["file"] = imagePath
	return nil
}

func (u *UsbGadget) SetMassStorageImage(imagePath string) error {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	return u.setMassStorageImageLocked(imagePath)
}

func (u *UsbGadget) forceEjectLocked() error {
	if err := u.setMassStorageImageLocked("\n"); !errors.Is(err, syscall.EBUSY) {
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
		err := u.setMassStorageImageLocked("\n")
		return errors.Join(err, u.rebindUsb(true))
	})
}

func (u *UsbGadget) ForceEjectMassStorageImage() error {
	u.configLock.Lock()
	defer u.configLock.Unlock()

	return u.forceEjectLocked()
}

func (u *UsbGadget) syncMassStorageImageFromKernel() {
	img, err := u.GetMassStorageImage()
	if err != nil || img == "" {
		return
	}
	if strings.HasPrefix(img, "/dev/nbd") {
		if err := u.forceEjectLocked(); err != nil {
			u.log.Warn().Err(err).Str("image", img).Msg("failed to eject stale nbd-backed image at init")
		}
		return
	}
	u.configMap["mass_storage_lun0"].attrs["file"] = img
	cdrom, ro := u.adoptLunModeFromKernel()
	u.log.Info().Str("image", img).Str("cdrom", cdrom).Str("ro", ro).Msg("adopted already-mounted mass storage image from kernel")
}

// adoptLunModeFromKernel reads the live cdrom and ro attributes back into the
// attribute set. The mounted mode is not persisted anywhere else, so without
// this a restart would rebuild the defaults and silently turn a disk-mounted
// image into a CD-ROM. It returns the adopted values, empty where the
// attribute could not be read.
func (u *UsbGadget) adoptLunModeFromKernel() (cdrom string, ro string) {
	lunPath, err := u.GetPath("mass_storage_lun0")
	if err != nil {
		u.log.Warn().Err(err).Msg("cannot resolve the mass storage LUN path, keeping the default mode")
		return "", ""
	}
	adopted := map[string]string{"cdrom": "", "ro": ""}
	for attr := range adopted {
		data, err := os.ReadFile(path.Join(lunPath, attr))
		if err != nil {
			u.log.Warn().Err(err).Str("attr", attr).Msg("cannot read the live LUN attribute, keeping its default")
			continue
		}
		val := strings.TrimSpace(string(data))
		if val == "" {
			u.log.Debug().Str("attr", attr).Msg("the live LUN attribute is empty, keeping its default")
			continue
		}
		u.configMap["mass_storage_lun0"].attrs[attr] = val
		adopted[attr] = val
	}
	return adopted["cdrom"], adopted["ro"]
}

var massStorageLun0Config = gadgetConfigItem{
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
