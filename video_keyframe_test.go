package kvm

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestKeyframeRequestsAreCoalescedAndRateLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var sent []time.Duration
		start := time.Now()
		k := keyframeRequester{send: func() error {
			mu.Lock()
			defer mu.Unlock()
			sent = append(sent, time.Since(start))
			return nil
		}}
		check := func(when string, want ...time.Duration) {
			t.Helper()
			synctest.Wait()
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(sent, want) {
				t.Fatalf("%s: keyframes sent at %v, want %v", when, sent, want)
			}
		}

		k.request()
		k.request()
		k.request()
		check("burst of requests", 0)

		time.Sleep(100 * time.Millisecond)
		k.request()
		k.request()
		check("requests inside the minimum interval", 0)
		time.Sleep(hardwareKeyframeMinInterval)
		check("end of the minimum interval", 0, hardwareKeyframeMinInterval)

		time.Sleep(time.Second)
		k.request()
		check("request after a quiet period", 0, hardwareKeyframeMinInterval, 100*time.Millisecond+hardwareKeyframeMinInterval+time.Second)
	})
}
