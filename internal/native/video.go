package native

import (
	"fmt"
	"os"
	"strings"
	"time"
)

const sleepModeFile = "/sys/devices/platform/ff470000.i2c/i2c-4/4-000f/sleep_mode"

// DefaultEDID is the default EDID for the video stream.
// CEA-861 extension with HDMI vendor block, audio support, and manufacturer ID CID.
// VESA reserves CID for a company without a PNP ID of its own. A CTA-861 Product
// Information Data Block in the extension then names the company by its IEEE OUI
// (BuildJet, 30-52-53). It holds no product name; the base block holds "JetKVM v1".
// Base block DTDs: 1920x1080@60 (preferred, DTD0), 1280x720@120 (DTD1). 1280x720@60
// is still advertised via the Standard Timings block (0x81C0 at offset 40). NVIDIA
// drivers ignore non-VIC DTDs in the CTA extension, so the high-refresh DTD has to
// live in the base block to be picked up by GeForce display settings.
const DefaultEDID = "00FFFFFFFFFFFF000D24010001EEFFC0302301038047287856EE91A3544C99260F5054000000D1C081C0318001010101010101010101023A801871382D40582C4500C48E2100001E773300A050D02B2030203500122C2100001A000000FD00174C0F5111000A202020202020000000FC004A65744B564D2076310A2020200180020328D1431004012309070783010000E200CFE40D100401E305000065030C001000E52130525300000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000EE"

// DisabledEDID is an internal sentinel that disables EDID and pulls HDMI HPD low.
const DisabledEDID = "__JETKVM_DISABLED_EDID__"

var extraLockTimeout = 5 * time.Second

// VideoState is the state of the video stream.
type VideoState struct {
	Ready          bool                 `json:"ready"`
	Streaming      VideoStreamingStatus `json:"streaming"`
	Error          string               `json:"error,omitempty"` //no_signal, no_lock, out_of_range
	Width          int                  `json:"width"`
	Height         int                  `json:"height"`
	FramePerSecond float64              `json:"fps"`
}

func isSleepModeSupported() bool {
	_, err := os.Stat(sleepModeFile)
	return err == nil
}

const sleepModeWaitTimeout = 3 * time.Second

func (n *Native) waitForVideoStreamingStatus(status VideoStreamingStatus) error {
	timeout := time.After(sleepModeWaitTimeout)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		if videoGetStreamingStatus() == status {
			return nil
		}
		select {
		case <-timeout:
			return fmt.Errorf("timed out waiting for video streaming status to be %s", status.String())
		case <-ticker.C:
		}
	}
}

// before calling this function, make sure to lock n.videoLock
func (n *Native) setSleepMode(enabled bool) error {
	if !n.sleepModeSupported {
		return nil
	}

	bEnabled := "0"
	shouldWait := false
	if enabled {
		bEnabled = "1"

		switch videoGetStreamingStatus() {
		case VideoStreamingStatusActive:
			n.l.Info().Msg("stopping video stream to enable sleep mode")
			videoStop()
			shouldWait = true
		case VideoStreamingStatusStopping:
			n.l.Info().Msg("video stream is stopping, will enable sleep mode in a few seconds")
			shouldWait = true
		}
	}

	if shouldWait {
		if err := n.waitForVideoStreamingStatus(VideoStreamingStatusInactive); err != nil {
			return err
		}
	}

	return os.WriteFile(sleepModeFile, []byte(bEnabled), 0644)
}

func (n *Native) getSleepMode() (bool, error) {
	if !n.sleepModeSupported {
		return false, nil
	}

	data, err := os.ReadFile(sleepModeFile)
	if err == nil {
		return strings.TrimSpace(string(data)) == "1", nil
	}

	return false, nil
}

// VideoSetSleepMode sets the sleep mode for the video stream.
func (n *Native) VideoSetSleepMode(enabled bool) error {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	return n.setSleepMode(enabled)
}

// VideoGetSleepMode gets the sleep mode for the video stream.
func (n *Native) VideoGetSleepMode() (bool, error) {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	return n.getSleepMode()
}

// VideoSleepModeSupported checks if the sleep mode is supported.
func (n *Native) VideoSleepModeSupported() bool {
	return n.sleepModeSupported
}

// useExtraLock uses the extra lock to execute a function.
// if the lock is currently held by another goroutine, returns an error.
//
// it's used to ensure that only one change is made to the video stream at a time.
// as the change usually requires to restart video streaming
//
// After fn succeeds, the extra lock stays held for extraLockTimeout so the
// capture chip can settle, but the caller returns at once: a timer releases
// the lock, so neither the caller nor n.videoLock waits out the window.
// The window is not ended early on videoGetStreamingStatus(): the restart in
// fn is synchronous, so the status is already active when fn returns, and an
// EDID change restarts streaming later from the format detection thread.
func (n *Native) useExtraLock(fn func() error) error {
	if !n.extraLock.TryLock() {
		return fmt.Errorf("the previous change hasn't been completed yet")
	}
	return n.runWithExtraLock(fn)
}

// runWithExtraLock runs fn while the caller holds n.extraLock and releases
// the lock at once if fn fails or panics, else extraLockTimeout later.
func (n *Native) runWithExtraLock(fn func() error) error {
	armed := false
	defer func() {
		if !armed {
			n.extraLock.Unlock()
		}
	}()
	if err := fn(); err != nil {
		return err
	}
	time.AfterFunc(extraLockTimeout, n.extraLock.Unlock)
	armed = true
	return nil
}

// VideoSetQualityFactor sets the quality factor for the video stream.
func (n *Native) VideoSetQualityFactor(factor float64) error {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	return n.useExtraLock(func() error {
		return videoSetStreamQualityFactor(factor)
	})
}

// VideoGetQualityFactor gets the quality factor for the video stream.
func (n *Native) VideoGetQualityFactor() (float64, error) {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	return videoGetStreamQualityFactor()
}

// VideoSetCodecType must be called before VideoStart(), not mid-stream.
func (n *Native) VideoSetCodecType(codecType int) error {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	return videoSetCodecType(codecType)
}

func (n *Native) VideoGetCodecType() (int, error) {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	return videoGetCodecType()
}

// VideoSetEDID sets the EDID for the video stream.
//
// Unlike VideoSetQualityFactor, it waits out the settle window of a previous
// change instead of failing: the host display code sets the EDID right after
// pulling HPD low, and a rejection would leave the target without a display.
// It waits before taking n.videoLock, so other video calls are not blocked.
// Disabling the EDID, or setting it while streaming is inactive, also waits
// but starts no new window.
func (n *Native) VideoSetEDID(edid string) error {
	disableEDID := edid == DisabledEDID
	if disableEDID {
		edid = ""
	} else if edid == "" {
		edid = DefaultEDID
	}

	n.extraLock.Lock()
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	if disableEDID || videoGetStreamingStatus() == VideoStreamingStatusInactive {
		defer n.extraLock.Unlock()
		return videoSetEDID(edid)
	}

	return n.runWithExtraLock(func() error {
		return videoSetEDID(edid)
	})
}

// VideoGetEDID gets the EDID for the video stream.
func (n *Native) VideoGetEDID() (string, error) {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	return videoGetEDID()
}

// VideoLogStatus gets the log status for the video stream.
func (n *Native) VideoLogStatus() (string, error) {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	return videoLogStatus(), nil
}

// VideoStop stops the video stream.
func (n *Native) VideoStop() error {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	videoStop()
	return nil
}

func (n *Native) VideoRequestKeyframe() error {
	videoRequestKeyframe()
	return nil
}

func (n *Native) VideoSnapshot(opts SnapshotOptions) (*Snapshot, error) {
	snapshotLock.Lock()
	defer snapshotLock.Unlock()

	start := time.Now()
	snapshot, err := videoSnapshot(opts)
	n.l.Debug().Err(err).Dur("took", time.Since(start)).Bool("fingerprintOnly", opts.FingerprintOnly).Msg("video snapshot")
	return snapshot, err
}

// VideoStart starts the video stream.
func (n *Native) VideoStart() error {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	// check if the chip is currently in sleep mode
	wasSleeping, _ := n.getSleepMode()

	// disable sleep mode before starting video
	_ = n.setSleepMode(false)

	// when waking from sleep, the capture chip needs time to re-lock the HDMI
	// signal before we can start streaming (similar to the delay in useExtraLock)
	if wasSleeping {
		n.l.Info().Msg("capture chip was sleeping, waiting for signal re-lock")
		time.Sleep(extraLockTimeout)
	}

	videoStart()
	return nil
}

// VideoGetStreamingStatus gets the streaming status of the video.
func (n *Native) VideoGetStreamingStatus() VideoStreamingStatus {
	n.videoLock.Lock()
	defer n.videoLock.Unlock()

	return videoGetStreamingStatus()
}
