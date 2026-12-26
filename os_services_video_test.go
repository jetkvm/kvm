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

// scheduledStream is OS Services with a running stream that takes a schedule.
// It returns how many bytes the KVM wrote to the sender since the last call.
func scheduledStream(t *testing.T) (written func() uint64) {
	t.Helper()
	s := testOSServices(t, osservices.Settings{VideoEnabled: true, Width: 1920, Height: 1080})
	s.video.ops = make(chan func(), 2)
	s.video.captureUntil = time.Now().Add(time.Hour)
	s.receive(t, 1, 1, le16s(1|osservices.VideoFlagSchedule, 0, 3840, 0, 2160, 0, 60, 0))
	s.video.presented.Store(true)
	s.do(s.video.tick)
	s.receive(t, 1, 4, []byte{1, 0, 0, 1}, le16s(1920, 0, 1080, 0, 60, 0), make([]byte, 16))
	last := uint64(0)
	written = func() (n uint64) {
		s.do(func(session *osservices.Session) {
			if !session.State().StreamStarted {
				t.Fatal("no stream")
			}
			last, n = session.Counters.BytesOut, session.Counters.BytesOut-last
		})
		return n
	}
	written()
	return written
}

func useSessionSwitches(t *testing.T) {
	t.Helper()
	before, release := currentSession, releaseHeldInput
	releaseHeldInput = func() {}
	t.Cleanup(func() { currentSession, releaseHeldInput = before, release })
}

func TestAReplacedBrowserDoesNotSteerTheCapture(t *testing.T) {
	useSessionTestGlobals(t)
	useSessionSwitches(t)
	written := scheduledStream(t)
	old, next := newInputTestSession(t), newInputTestSession(t)
	takeOverCurrentSession(old)
	written()
	if err := rpcSetVideoSchedule(old, 16667, 0); err != nil || written() == 0 {
		t.Fatalf("the current browser did not steer: %v", err)
	}

	takeOverCurrentSession(next)
	if written() == 0 {
		t.Error("the schedule of the replaced browser stayed")
	}
	if err := rpcSetVideoSchedule(old, 16667, 0); !errors.Is(err, errSessionInputRetired) || written() != 0 {
		t.Errorf("a replaced browser steered: %v", err)
	}
	if err := rpcSetVideoSchedule(nil, 16667, 0); err != nil || written() == 0 {
		t.Errorf("an API call without a browser did not steer: %v", err)
	}
	endSessionInput(next)
	if written() == 0 {
		t.Error("the schedule stayed after the last browser")
	}
}

func TestTheBrowserThatTakesOverGetsThePlayoutDelayOfTheSource(t *testing.T) {
	useSessionTestGlobals(t)
	useSessionSwitches(t)
	takeOver := func(before uint8) uint8 {
		browser := newInputTestSession(t)
		browser.videoPlayout, browser.videoPlayoutMax10ms = playoutdelay.New(before), 5
		takeOverCurrentSession(browser)
		return browser.videoPlayout.VideoMax()
	}

	testOSServices(t, osservices.Settings{})
	if got := takeOver(0); got != 5 {
		t.Errorf("maximum delay with the hardware capture = %d, want 5", got)
	}
	scheduledStream(t)
	if got := takeOver(5); got != 0 {
		t.Errorf("maximum delay with scheduled video = %d, want 0", got)
	}
}
