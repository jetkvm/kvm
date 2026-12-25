package ffs

import (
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
	urgentBlocked := func() bool {
		var signals unix.Sigset_t
		if err := unix.PthreadSigmask(unix.SIG_BLOCK, nil, &signals); err != nil {
			t.Error(err)
		}
		return signals.Val[0]&(1<<(unix.SIGURG-1)) != 0
	}
	threads := make([]int, 4)
	var kept, ended sync.WaitGroup
	kept.Add(len(threads))
	for i := range threads {
		ended.Go(func() {
			release, err := keepThread()
			if err != nil {
				t.Error(err)
			}
			threads[i] = unix.Gettid()
			if !urgentBlocked() {
				t.Error("SIGURG can interrupt the thread")
			}
			kept.Done()
			kept.Wait()
			release()
		})
	}
	ended.Wait()
	time.Sleep(50 * time.Millisecond)
	for _, thread := range threads {
		if err := unix.Tgkill(unix.Getpid(), thread, 0); err != nil {
			t.Errorf("thread %d ended with its goroutine: %v", thread, err)
		}
	}
	for range 100 {
		if urgentBlocked() {
			t.Fatal("a thread still blocks SIGURG")
		}
		time.Sleep(time.Millisecond)
	}
}
