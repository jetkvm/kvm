package kvm

import (
	"errors"
	"testing"
	"time"
)

func mustWindows(t *testing.T, schedule DisplaySchedule) displayWindows {
	t.Helper()
	windows, err := schedule.windows()
	if err != nil {
		t.Fatalf("schedule %+v refused: %v", schedule, err)
	}
	return windows
}

func TestDisplayWindowOverMidnightAndWithinADay(t *testing.T) {
	windows := mustWindows(t, DisplaySchedule{
		Dim:      DisplayWindow{Enabled: true, Start: "20:00", End: "23:00"},
		Off:      DisplayWindow{Enabled: true, Start: "22:00", End: "06:00"},
		Timezone: "UTC",
	})
	cases := []struct {
		clock      string
		dim, off   bool
		wantReason string
	}{
		{"19:59", false, false, "before both"},
		{"20:00", true, false, "the dim start is inside"},
		{"21:59", true, false, "dim only"},
		{"22:00", true, true, "both"},
		{"23:00", false, true, "the dim end is outside"},
		{"00:00", false, true, "after midnight"},
		{"05:59", false, true, "last minute of off"},
		{"06:00", false, false, "the off end is outside"},
	}
	for _, c := range cases {
		at, _ := time.Parse("2006-01-02 15:04", "2026-07-01 "+c.clock)
		dim, off := windows.at(at)
		if dim != c.dim || off != c.off {
			t.Errorf("%s (%s): dim %v off %v, want dim %v off %v", c.clock, c.wantReason, dim, off, c.dim, c.off)
		}
	}
}

func TestDisplayWindowFollowsDaylightTimeOfItsZone(t *testing.T) {
	windows := mustWindows(t, DisplaySchedule{
		Dim:      DisplayWindow{Start: "20:00", End: "23:00"},
		Off:      DisplayWindow{Enabled: true, Start: "22:00", End: "06:00"},
		Timezone: "Europe/Stockholm",
	})
	cases := []struct {
		utc string
		off bool
	}{
		{"2026-01-15 20:59", false},
		{"2026-01-15 21:00", true},
		{"2026-01-16 04:59", true},
		{"2026-01-16 05:00", false},
		{"2026-03-28 21:00", true},
		{"2026-03-29 03:59", true},
		{"2026-03-29 04:00", false},
		{"2026-07-01 19:59", false},
		{"2026-07-01 20:00", true},
		{"2026-10-25 03:59", true},
		{"2026-10-25 04:59", true},
		{"2026-10-25 05:00", false},
	}
	for _, c := range cases {
		at, _ := time.Parse("2006-01-02 15:04", c.utc)
		if _, off := windows.at(at); off != c.off {
			t.Errorf("%s UTC: off %v, want %v", c.utc, off, c.off)
		}
	}
}

func TestDisplayScheduleRefusesWhatItCannotUse(t *testing.T) {
	window := DisplayWindow{Enabled: true, Start: "22:00", End: "06:00"}
	off := DisplayWindow{Start: "22:00", End: "06:00"}
	refused := map[string]DisplaySchedule{
		"a window without a zone": {Dim: window, Off: off},
		"an unknown zone":         {Dim: window, Off: off, Timezone: "Mars/Olympus"},
		"the zone of the process": {Dim: window, Off: off, Timezone: "Local"},
		"equal times":             {Dim: DisplayWindow{Start: "07:00", End: "07:00"}, Off: off, Timezone: "UTC"},
		"an hour of 24":           {Dim: DisplayWindow{Start: "24:00", End: "06:00"}, Off: off, Timezone: "UTC"},
		"an hour of one digit":    {Dim: DisplayWindow{Start: "7:00", End: "09:00"}, Off: off, Timezone: "UTC"},
		"seconds":                 {Dim: off, Off: DisplayWindow{Start: "22:00:00", End: "06:00"}, Timezone: "UTC"},
		"no times":                {Dim: off, Off: DisplayWindow{}, Timezone: "UTC"},
	}
	for name, schedule := range refused {
		if _, err := schedule.windows(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}

	if _, err := defaultDisplaySchedule.windows(); err != nil {
		t.Errorf("the default schedule, with no window and no zone, was refused: %v", err)
	}
}

func TestScheduledBrightnessTakesTheDarkestRule(t *testing.T) {
	settings := BacklightSettings{MaxBrightness: 64, DimAfter: 120, OffAfter: 1800}
	never := BacklightSettings{MaxBrightness: 64}
	cases := []struct {
		name       string
		settings   BacklightSettings
		dim, off   bool
		idle       time.Duration
		touched    bool
		touchIdle  time.Duration
		brightness int
	}{
		{"no window, fresh", settings, false, false, 0, false, 0, 64},
		{"no window, dim timer", settings, false, false, 120 * time.Second, false, 0, 32},
		{"no window, off timer", settings, false, false, 1800 * time.Second, false, 0, 0},
		{"dim window, fresh", settings, true, false, 0, false, 0, 32},
		{"dim window, off timer is darker", settings, true, false, 1800 * time.Second, false, 0, 0},
		{"off window", settings, false, true, 0, false, 0, 0},
		{"both windows", settings, true, true, 0, false, 0, 0},
		{"off window, touched", settings, false, true, 5 * time.Second, true, 5 * time.Second, 64},
		{"off window, touch lasts to the dim timer", settings, false, true, 119 * time.Second, true, 119 * time.Second, 64},
		{"off window, touch is over at the dim timer", settings, false, true, 120 * time.Second, true, 120 * time.Second, 0},
		{"off window, off timer only", BacklightSettings{MaxBrightness: 64, OffAfter: 300}, false, true, 299 * time.Second, true, 299 * time.Second, 64},
		{"off window, no timers, touch lasts 30 s", never, false, true, 29 * time.Second, true, 29 * time.Second, 64},
		{"off window, no timers, after 30 s", never, false, true, 30 * time.Second, true, 30 * time.Second, 0},
		{"dim window, no timers, never touched", never, true, false, time.Hour, false, 0, 32},
		{"display off", BacklightSettings{}, true, false, 0, true, 0, 0},
	}
	for _, c := range cases {
		got := scheduledBrightness(c.settings, c.dim, c.off, c.idle, c.touched, c.touchIdle)
		if got != c.brightness {
			t.Errorf("%s: brightness %d, want %d", c.name, got, c.brightness)
		}
	}
}

func useBacklightTestState(t *testing.T, synced bool, schedule DisplaySchedule) {
	t.Helper()
	originalConfig := config
	originalSynced := displayClockSynced
	originalWrite := writeBacklight
	writeBacklight = func(int, string) error { return nil }
	c := getDefaultConfig()
	c.DisplayMaxBrightness = 64
	c.DisplayDimAfterSec = 120
	c.DisplayOffAfterSec = 1800
	config = &c
	displayClockSynced = func() bool { return synced }

	backlightLock.Lock()
	backlightLevel = -1
	backlightRefused = -1
	backlightWokeAt = time.Now()
	backlightTouched = false
	backlightWindows = mustWindows(t, schedule)
	backlightLock.Unlock()

	t.Cleanup(func() {
		config = originalConfig
		displayClockSynced = originalSynced
		writeBacklight = originalWrite
		backlightLock.Lock()
		backlightLevel = -1
		backlightRefused = -1
		backlightWindows = displayWindows{}
		backlightLock.Unlock()
	})
}

func backlightLevelAfterTimer() int {
	backlightLock.Lock()
	defer backlightLock.Unlock()
	updateBacklightLocked(time.Now(), "test")
	return backlightLevel
}

func windowsAroundNow(dim, off bool) DisplaySchedule {
	now := time.Now().UTC()
	start, end := now.Add(-time.Hour).Format("15:04"), now.Add(time.Hour).Format("15:04")
	return DisplaySchedule{
		Dim:      DisplayWindow{Enabled: dim, Start: start, End: end},
		Off:      DisplayWindow{Enabled: off, Start: start, End: end},
		Timezone: "UTC",
	}
}

func TestOnlyATouchWakesTheDisplayInAWindow(t *testing.T) {
	useBacklightTestState(t, true, windowsAroundNow(false, true))

	if level := backlightLevelAfterTimer(); level != 0 {
		t.Fatalf("in the off window the brightness is %d, want 0", level)
	}

	noticeDisplay("cloud_state_changed")
	if level := backlightLevelAfterTimer(); level != 0 {
		t.Fatalf("a state change in the off window gave brightness %d, want 0", level)
	}

	wakeDisplay("indev_event")
	if level := backlightLevelAfterTimer(); level != 64 {
		t.Fatalf("a touch in the off window gave brightness %d, want 64", level)
	}

	backlightLock.Lock()
	backlightWokeAt = time.Now().Add(-120 * time.Second)
	backlightTouchedAt = backlightWokeAt
	backlightLock.Unlock()
	if level := backlightLevelAfterTimer(); level != 0 {
		t.Fatalf("after the dim timer the brightness is %d, want 0", level)
	}
}

func TestATouchOnALitDisplayCountsAsUse(t *testing.T) {
	useBacklightTestState(t, true, windowsAroundNow(false, true))
	pass := func(d time.Duration) {
		backlightLock.Lock()
		backlightWokeAt = backlightWokeAt.Add(-d)
		backlightTouchedAt = backlightTouchedAt.Add(-d)
		backlightLock.Unlock()
	}

	wakeDisplay("indev_event")
	pass(100 * time.Second)
	if level := backlightLevelAfterTimer(); level != 64 {
		t.Fatalf("100 s after a touch in the off window the brightness is %d, want 64", level)
	}

	wakeDisplay("indev_event")
	pass(100 * time.Second)
	if level := backlightLevelAfterTimer(); level != 64 {
		t.Fatalf("100 s after a second touch the brightness is %d, want 64", level)
	}

	pass(20 * time.Second)
	if level := backlightLevelAfterTimer(); level != 0 {
		t.Fatalf("120 s after the last touch the brightness is %d, want 0", level)
	}
}

func TestARefusedBacklightWriteIsTriedAgain(t *testing.T) {
	useBacklightTestState(t, true, defaultDisplaySchedule)
	var written []int
	refuse := true
	writeBacklight = func(level int, _ string) error {
		if refuse {
			return errors.New("refused")
		}
		written = append(written, level)
		return nil
	}

	wakeDisplay("indev_event")
	if level := backlightLevelAfterTimer(); level != -1 {
		t.Fatalf("after a refused write the known brightness is %d, want none", level)
	}

	refuse = false
	if level := backlightLevelAfterTimer(); level != 64 {
		t.Fatalf("after the next timer the brightness is %d, want 64", level)
	}
	backlightLevelAfterTimer()
	if len(written) != 1 || written[0] != 64 {
		t.Fatalf("the backlight was written %v, want one write of 64", written)
	}
}

func TestAWindowWaitsForTheNetworkTime(t *testing.T) {
	useBacklightTestState(t, false, windowsAroundNow(false, true))

	if level := backlightLevelAfterTimer(); level != 64 {
		t.Fatalf("without network time the brightness is %d, want 64", level)
	}
}

func TestAStateChangeWakesTheDisplayOutsideAWindow(t *testing.T) {
	useBacklightTestState(t, true, defaultDisplaySchedule)

	backlightLock.Lock()
	backlightWokeAt = time.Now().Add(-time.Hour)
	backlightLock.Unlock()
	if level := backlightLevelAfterTimer(); level != 0 {
		t.Fatalf("after the off timer the brightness is %d, want 0", level)
	}

	noticeDisplay("cloud_state_changed")
	if level := backlightLevelAfterTimer(); level != 64 {
		t.Fatalf("a state change gave brightness %d, want 64", level)
	}
}

func TestAStateChangeInAWindowLeavesTheIdleTimersAlone(t *testing.T) {
	useBacklightTestState(t, true, windowsAroundNow(true, false))

	if level := backlightLevelAfterTimer(); level != 32 {
		t.Fatalf("in the dim window the brightness is %d, want 32", level)
	}

	backlightLock.Lock()
	backlightWokeAt = time.Now().Add(-time.Hour)
	backlightLock.Unlock()
	if level := backlightLevelAfterTimer(); level != 0 {
		t.Fatalf("after the off timer in the dim window the brightness is %d, want 0", level)
	}

	noticeDisplay("cloud_state_changed")
	if level := backlightLevelAfterTimer(); level != 0 {
		t.Fatalf("a state change in the dim window gave brightness %d, want 0", level)
	}

	wakeDisplay("indev_event")
	if level := backlightLevelAfterTimer(); level != 64 {
		t.Fatalf("a touch in the dim window gave brightness %d, want 64", level)
	}
}
