package native

import (
	"errors"
	"sync"
	"time"
)

type SnapshotOptions struct {
	CropX      int
	CropY      int
	CropWidth  int
	CropHeight int
	Timeout    time.Duration

	// The snapshot is scaled down to fit MaxWidth x MaxHeight. 0: the
	// default of 1280x720.
	MaxWidth  int
	MaxHeight int

	FingerprintOnly bool
}

type Snapshot struct {
	JPEG         []byte
	SourceWidth  int
	SourceHeight int
	Width        int
	Height       int
	Fingerprint  uint64
	// OSServices: OS Services made the image from its video. Otherwise the
	// image is from the capture.
	OSServices bool
}

var (
	snapshotLock sync.Mutex

	ErrSnapshotNoFrame = errors.New("the video capture has no frame")
)

type JPEGStream struct {
	Enabled bool
	FPS     int
	Quality int
}
