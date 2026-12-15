package kvm

import (
	"errors"
	"fmt"
	"sync"
	"time"
	_ "time/tzdata"
)

const displayWindowTouchLit = 30 * time.Second

type DisplayWindow struct {
	Enabled bool   `json:"enabled"`
	Start   string `json:"start"`
	End     string `json:"end"`
}

type DisplaySchedule struct {
	Dim      DisplayWindow `json:"dim"`
	Off      DisplayWindow `json:"off"`
	Timezone string        `json:"timezone"`
}

var defaultDisplaySchedule = DisplaySchedule{
	Dim: DisplayWindow{Start: "20:00", End: "23:00"},
	Off: DisplayWindow{Start: "22:00", End: "06:00"},
}

type displayWindowMinutes struct {
	enabled    bool
	start, end int
}

type displayWindows struct {
	dim, off displayWindowMinutes
	location *time.Location
}

func minuteOfDay(value string) (int, bool) {
	t, err := time.Parse("15:04", value)
	if err != nil || len(value) != 5 {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

func (w DisplayWindow) minutes(name string) (displayWindowMinutes, error) {
	start, startOk := minuteOfDay(w.Start)
	end, endOk := minuteOfDay(w.End)
	if !startOk || !endOk {
		return displayWindowMinutes{}, fmt.Errorf("the %s window needs a start and an end as HH:MM", name)
	}
	if start == end {
		return displayWindowMinutes{}, fmt.Errorf("the %s window needs an end that differs from its start", name)
	}
	return displayWindowMinutes{enabled: w.Enabled, start: start, end: end}, nil
}

func (s DisplaySchedule) windows() (displayWindows, error) {
	dim, err := s.Dim.minutes("dim")
	if err != nil {
		return displayWindows{}, err
	}
	off, err := s.Off.minutes("off")
	if err != nil {
		return displayWindows{}, err
	}
	if s.Timezone == "" {
		if dim.enabled || off.enabled {
			return displayWindows{}, errors.New("a window needs a time zone")
		}
		return displayWindows{dim: dim, off: off}, nil
	}
	location, err := time.LoadLocation(s.Timezone)
	if err != nil || s.Timezone == "Local" {
		return displayWindows{}, fmt.Errorf("unknown time zone %q", s.Timezone)
	}
	return displayWindows{dim: dim, off: off, location: location}, nil
}

func (w displayWindowMinutes) contains(minute int) bool {
	if !w.enabled {
		return false
	}
	if w.start < w.end {
		return minute >= w.start && minute < w.end
	}
	return minute >= w.start || minute < w.end
}

func (w displayWindows) at(now time.Time) (inDim, inOff bool) {
	if w.location == nil {
		return false, false
	}
	local := now.In(w.location)
	minute := local.Hour()*60 + local.Minute()
	return w.dim.contains(minute), w.off.contains(minute)
}

func idleBrightness(settings BacklightSettings, idle time.Duration) int {
	if settings.OffAfter != 0 && idle >= time.Duration(settings.OffAfter)*time.Second {
		return 0
	}
	if settings.DimAfter != 0 && idle >= time.Duration(settings.DimAfter)*time.Second {
		return settings.MaxBrightness / 2
	}
	return settings.MaxBrightness
}

func scheduledBrightness(settings BacklightSettings, inDim, inOff bool, idle time.Duration, touched bool, touchIdle time.Duration) int {
	value := idleBrightness(settings, idle)
	if !inDim && !inOff {
		return value
	}
	lit := displayWindowTouchLit
	if settings.DimAfter != 0 {
		lit = time.Duration(settings.DimAfter) * time.Second
	} else if settings.OffAfter != 0 {
		lit = time.Duration(settings.OffAfter) * time.Second
	}
	if touched && touchIdle < lit {
		return value
	}
	limit := settings.MaxBrightness / 2
	if inOff {
		limit = 0
	}
	return min(value, limit)
}

var displayScheduleLock sync.Mutex

func rpcGetDisplaySchedule() (*DisplaySchedule, error) {
	displayScheduleLock.Lock()
	defer displayScheduleLock.Unlock()

	schedule := config.DisplaySchedule
	return &schedule, nil
}

func rpcSetDisplaySchedule(params DisplaySchedule) error {
	windows, err := params.windows()
	if err != nil {
		return err
	}

	displayScheduleLock.Lock()
	defer displayScheduleLock.Unlock()

	previous := config.DisplaySchedule
	config.DisplaySchedule = params
	if err := SaveConfig(); err != nil {
		config.DisplaySchedule = previous
		return fmt.Errorf("failed to save config: %w", err)
	}

	logger.Info().Interface("schedule", params).Msg("rpc: display: schedule applied")
	setBacklightWindows(windows)
	return nil
}
