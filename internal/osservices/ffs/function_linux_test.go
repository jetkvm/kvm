package ffs

import (
	"runtime"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The native video process gets SIGTERM when the thread that started it ends,
// and the reader can run on that thread. So the thread must go on after the
// reader, with the signals that it had. Go never ends the main thread, so the
// test needs more than one.
func TestKeepThreadGivesTheThreadBack(t *testing.T) {
	blocked := func() (signals unix.Sigset_t) {
		if err := unix.PthreadSigmask(unix.SIG_BLOCK, nil, &signals); err != nil {
			t.Error(err)
		}
		return signals
	}
	threads := make([]int, 4)
	var kept, ended sync.WaitGroup
	kept.Add(len(threads))
	for i := range threads {
		ended.Go(func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			before := blocked()
			release, err := keepThread()
			if err != nil {
				t.Error(err)
			}
			threads[i] = unix.Gettid()
			if blocked().Val[0]&(1<<(unix.SIGURG-1)) == 0 {
				t.Error("SIGURG can interrupt the thread")
			}
			for _, fault := range []unix.Signal{unix.SIGSEGV, unix.SIGBUS, unix.SIGFPE, unix.SIGILL, unix.SIGTRAP} {
				if blocked().Val[0]&(1<<(fault-1)) != 0 {
					t.Errorf("%v is blocked on the thread", fault)
				}
			}
			kept.Done()
			kept.Wait()
			release()
			if blocked() != before {
				t.Error("the thread does not have its signals back")
			}
		})
	}
	ended.Wait()
	time.Sleep(50 * time.Millisecond)
	for _, thread := range threads {
		if err := unix.Tgkill(unix.Getpid(), thread, 0); err != nil {
			t.Errorf("thread %d ended with its goroutine: %v", thread, err)
		}
	}
}
