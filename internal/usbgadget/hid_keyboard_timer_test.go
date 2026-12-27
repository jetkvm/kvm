package usbgadget

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestStaleAutoReleaseKeepsNewPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const key = 4
		u := newTestGadgetWithKeyboard(t, nil)
		u.enabledDevices.Keyboard = false
		u.kbdAutoReleaseTimers = make(map[byte]*time.Timer)
		defer u.CancelAllAutoReleaseTimers()
		timerForKey := func() *time.Timer {
			u.kbdAutoReleaseLock.Lock()
			defer u.kbdAutoReleaseLock.Unlock()
			return u.kbdAutoReleaseTimers[key]
		}

		if err := u.KeypressReport(key, true); err != nil {
			t.Fatal(err)
		}
		first := timerForKey()
		if err := u.KeypressReport(key, false); err != nil {
			t.Fatal(err)
		}
		if err := u.KeypressReport(key, true); err != nil {
			t.Fatal(err)
		}
		second := timerForKey()

		// Run the old callback as if it had already started when Stop was called.
		first.Reset(0)
		synctest.Wait()
		if got := u.GetKeysDownState().Keys[0]; got != key {
			t.Fatalf("stale callback released the new press: got key %d, want %d", got, key)
		}
		if second == nil || timerForKey() != second {
			t.Fatal("stale callback removed the new timer")
		}

		time.Sleep(DefaultAutoReleaseDuration)
		synctest.Wait()
		if got := u.GetKeysDownState().Keys[0]; got != 0 {
			t.Fatalf("current timer did not release key %d", got)
		}
	})
}
