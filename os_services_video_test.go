package kvm

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jetkvm/kvm/internal/native"
	"github.com/jetkvm/kvm/internal/osservices/ffs"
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
