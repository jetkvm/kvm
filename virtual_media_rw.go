package kvm

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jetkvm/kvm/internal/sync"
)

// A disk image from storage mounted as Disk can be writable by the host
// (#1361). config.MassStorageWritable is the default the mount dialog
// starts from. CD-ROM and URL images stay read-only.

func rpcGetMassStorageWritable() (bool, error) {
	return config.MassStorageWritable, nil
}

func rpcSetMassStorageWritable(enabled bool) error {
	previous := config.MassStorageWritable
	config.MassStorageWritable = enabled
	if err := SaveConfig(); err != nil {
		config.MassStorageWritable = previous // MQTT mounts must not use a setting that was not saved
		return err
	}
	return nil
}

// errIfMountedReadWriteLocked needs virtualMediaStateMutex held, so a mount
// cannot slip in before the caller is done with the file.
func errIfMountedReadWriteLocked(filename string) error {
	if s := currentVirtualMediaState; s != nil && s.Writable && s.Filename == filename {
		return fmt.Errorf("%s is mounted read-write; unmount it first", filename)
	}
	return nil
}

func syncImageFile(imagePath string) error {
	f, err := os.Open(imagePath)
	if err == nil {
		err = f.Sync()
		f.Close()
	}
	if err != nil {
		logger.Warn().Err(err).Str("image", imagePath).Msg("failed to sync the read-write image")
	}
	return err
}

func syncReadWriteImageLocked() {
	if s := currentVirtualMediaState; s != nil && s.Writable {
		_ = syncImageFile(filepath.Join(imagesFolder, s.Filename))
	}
}

// syncReadWriteImage flushes a read-write image, at shutdown or when USB
// mass storage is turned off.
func syncReadWriteImage() {
	virtualMediaStateMutex.RLock()
	defer virtualMediaStateMutex.RUnlock()
	syncReadWriteImageLocked()
}

// stopFlush ends the periodic flush of the mounted read-write image. It is
// guarded by virtualMediaStateMutex.
var stopFlush chan struct{}

// setFlushLocked stops the periodic flush and starts one for state when it
// is read-write, so a host that never ejects still gets its writes stored.
func setFlushLocked(state *VirtualMediaState) {
	if stopFlush != nil {
		close(stopFlush)
		stopFlush = nil
	}
	if state != nil && state.Writable {
		stopFlush = make(chan struct{})
		go flushWhileChanged(filepath.Join(imagesFolder, state.Filename), 5*time.Second, syncImageFile, stopFlush)
	}
}

// flushWhileChanged flushes imagePath every interval when its size or
// modification time changed, until stop is closed. A failed flush is retried.
func flushWhileChanged(imagePath string, interval time.Duration, flush func(string) error, stop <-chan struct{}) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var last os.FileInfo
	last, _ = os.Stat(imagePath)
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		info, err := os.Stat(imagePath)
		if err != nil || (last != nil && info.Size() == last.Size() && info.ModTime().Equal(last.ModTime())) {
			continue
		}
		if flush(imagePath) == nil {
			last = info
		}
	}
}

// Windows reads write protection when it enumerates the device and keeps it
// across a medium change. hostDisk is the ro of the disk drive as the host
// last saw it: at the last enumeration or app start, or the last disk mount
// since then. A disk mount with another ro reconnects USB once.
var hostDisk struct {
	sync.Mutex
	known, readOnly bool
}

// Both hold hostDisk while they read or set the drive's ro, so an enumeration
// cannot record a mount's new ro before the mount compares it.

func noteHostEnumerated() {
	hostDisk.Lock()
	defer hostDisk.Unlock()
	if readOnly, err := gadget.GetMassStorageDiskReadOnly(); err == nil {
		hostDisk.known, hostDisk.readOnly = true, readOnly
	}
}

// noteDiskMount sets a disk image with set and reconnects USB once if its ro
// differs from the one the host saw.
func noteDiskMount(readOnly bool, set func() error) error {
	hostDisk.Lock()
	err := set()
	changed := err == nil && hostDisk.known && hostDisk.readOnly != readOnly
	if err == nil {
		hostDisk.known, hostDisk.readOnly = true, readOnly
	}
	hostDisk.Unlock()
	if changed {
		reconnectUSB()
	}
	return err
}

// reconnectUSB makes the host enumerate the device again, with the recovery
// timer reset around it so the recovery poller leaves the short detach alone.
var reconnectUSB = func() {
	osServicesNoteKVMRestart()
	setUSBRecoveryTimer(time.Now())
	defer setUSBRecoveryTimer(time.Now())
	if err := gadget.SoftReconnect(); err != nil {
		logger.Warn().Err(err).Msg("failed to reconnect USB after a change of the disk drive's access")
	}
}
