package kvm

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/native"
	"github.com/jetkvm/kvm/internal/osservices"
	"github.com/jetkvm/kvm/internal/osservices/ffs"
	"github.com/jetkvm/kvm/internal/playoutdelay"
)

// failingEDIDNative fails the first two EDID writes, which are all writes of
// one display change. The first write waits for release.
type failingEDIDNative struct {
	native.EmptyNativeInterface
	writing chan struct{}
	release chan struct{}
	writes  atomic.Int32
}

func (n *failingEDIDNative) VideoSetEDID(string) error {
	write := n.writes.Add(1)
	if write == 1 {
		close(n.writing)
		<-n.release
	}
	if write <= 2 {
		return errors.New("no EDID")
	}
	return nil
}

func TestAFailedDisplayChangeKeepsANewerRequestForTheSameDisplay(t *testing.T) {
	useSessionTestGlobals(t)
	display := &failingEDIDNative{writing: make(chan struct{}), release: make(chan struct{})}
	nativeInstance = display
	hostDisplayAdvertiseLock.Lock()
	hostDisplayAdvertised = false
	hostDisplayAdvertiseLock.Unlock()

	service := &osServicesService{start: time.Now(), stateSignal: make(chan struct{}, 1)}
	service.link = ffs.NewLink(osServicesLogger, "")
	service.video.init(service)
	previous := osServices
	osServices = service
	t.Cleanup(func() {
		close(service.video.ops)
		close(service.video.frames)
		osServices = previous
	})

	service.DisplayPresent(1920, 1080, 1, true)
	<-display.writing
	service.DisplayPresent(1920, 1080, 1, false)
	service.DisplayPresent(1920, 1080, 1, true)
	close(display.release)
	done := make(chan struct{})
	service.video.ops <- func() { close(done) }
	<-done

	if !service.video.presented.Load() || !service.video.owned.Load() {
		t.Errorf("presented = %t, owned = %t after the newest request, want both",
			service.video.presented.Load(), service.video.owned.Load())
	}
}

func TestAReplacedBrowserDoesNotSteerTheCapture(t *testing.T) {
	useSessionTestGlobals(t)
	testOSServices(t, osservices.Settings{})
	before, release := currentSession, releaseHeldInput
	releaseHeldInput = func() {}
	t.Cleanup(func() { currentSession, releaseHeldInput = before, release })
	old, next := newInputTestSession(t), newInputTestSession(t)
	takeOverCurrentSession(old)
	if err := rpcSetVideoSchedule(old, 16667, 0); err != nil {
		t.Fatalf("the current browser cannot steer: %v", err)
	}

	takeOverCurrentSession(next)
	if err := rpcSetVideoSchedule(old, 16667, 0); !errors.Is(err, errSessionInputRetired) {
		t.Errorf("a replaced browser got %v, want %v", err, errSessionInputRetired)
	}
	if err := rpcSetVideoSchedule(nil, 0, 0); err != nil {
		t.Errorf("an API call without a browser got %v", err)
	}
}

func TestABrowserThatTakesOverHardwareCaptureGetsItsPlayoutDelay(t *testing.T) {
	testOSServices(t, osservices.Settings{})
	// Service video, which takes no delay, was shown when this session began.
	browser := &Session{videoPlayout: playoutdelay.New(0), videoPlayoutMax10ms: 5}

	osServicesBrowserTookOver(browser)

	if got := browser.videoPlayout.VideoMax(); got != 5 {
		t.Errorf("maximum playout delay = %d, want 5", got)
	}
}
