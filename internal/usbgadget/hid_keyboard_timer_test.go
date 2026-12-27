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

		if err := u.KeypressReport(key, true); err != nil {
			t.Fatal(err)
		}
		first := u.kbdAutoReleaseTimers[key]
		if err := u.KeypressReport(key, false); err != nil {
			t.Fatal(err)
		}
		if err := u.KeypressReport(key, true); err != nil {
			t.Fatal(err)
		}
		second := u.kbdAutoReleaseTimers[key]

		// Run the old callback as if it had already started when Stop was called.
		first.Reset(0)
		synctest.Wait()
		if got := u.GetKeysDownState().Keys[0]; got != key {
			t.Fatalf("stale callback released the new press: got key %d, want %d", got, key)
		}
		if second == nil || u.kbdAutoReleaseTimers[key] != second {
			t.Fatal("stale callback removed the new timer")
		}

		time.Sleep(DefaultAutoReleaseDuration)
		synctest.Wait()
		if got := u.GetKeysDownState().Keys[0]; got != 0 {
			t.Fatalf("current timer did not release key %d", got)
		}
	})
}
