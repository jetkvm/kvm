package kvm

import (
	"encoding/binary"
	"errors"
	"slices"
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

// schedule is one video.schedule for the sender.
type schedule struct {
	periodUS uint32
	shiftUS  int32
}

type scheduleRecorder struct {
	*osServicesService
	sent []schedule
}

func (r *scheduleRecorder) TryWrite(envelope, head, body []byte) bool {
	r.sent = append(r.sent, schedule{binary.LittleEndian.Uint32(head), int32(binary.LittleEndian.Uint32(head[4:]))})
	return true
}

// scheduledStream is OS Services with a running stream that takes a schedule.
// It returns the schedules that the KVM sent since the last call.
func scheduledStream(t *testing.T) (sent func() []schedule) {
	t.Helper()
	recorder := &scheduleRecorder{}
	s := testOSServicesOn(t, osservices.Settings{VideoEnabled: true, Width: 1920, Height: 1080},
		func(s *osServicesService) osservices.Platform {
			recorder.osServicesService = s
			return recorder
		})
	s.video.ops = make(chan func(), 2)
	s.video.captureUntil = time.Now().Add(time.Hour)
	s.receive(t, 1, 1, le16s(1|osservices.VideoFlagSchedule, 0, 3840, 0, 2160, 0, 60, 0))
	s.video.presented.Store(true)
	s.do(s.video.tick)
	s.receive(t, 1, 4, []byte{1, 0, 0, 1}, le16s(1920, 0, 1080, 0, 60, 0), make([]byte, 16))
	return func() []schedule {
		var last []schedule
		s.do(func(session *osservices.Session) {
			if !session.State().StreamStarted {
				t.Fatal("no stream")
			}
			last, recorder.sent = recorder.sent, nil
		})
		return last
	}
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
	sent := scheduledStream(t)
	expect := func(what string, want ...schedule) {
		t.Helper()
		if got := sent(); !slices.Equal(got, want) {
			t.Errorf("%s: the sender got %v, want %v", what, got, want)
		}
	}
	old, next := newInputTestSession(t), newInputTestSession(t)
	takeOverCurrentSession(old)
	sent()
	if err := rpcSetVideoSchedule(old, 16667, -4000); err != nil {
		t.Fatal(err)
	}
	expect("the current browser", schedule{16667, -4000})

	takeOverCurrentSession(next)
	expect("a takeover", schedule{0, 0})
	if err := rpcSetVideoSchedule(old, 16667, 0); !errors.Is(err, errSessionInputRetired) {
		t.Errorf("a replaced browser steered: %v", err)
	}
	expect("the replaced browser")
	if err := rpcSetVideoSchedule(next, 20000, 0); err != nil {
		t.Fatal(err)
	}
	expect("the next browser", schedule{20000, 0})
	endSessionInput(next)
	expect("the end of the last browser", schedule{0, 0})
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
