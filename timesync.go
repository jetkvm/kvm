package kvm

import (
	"strconv"
	"time"

	"github.com/jetkvm/kvm/internal/timesync"
)

var (
	timeSync       *timesync.TimeSync
	builtTimestamp string
)

func builtTime() (time.Time, error) {
	ts, err := strconv.ParseInt(builtTimestamp, 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.Unix(ts, 0), nil
}

func isTimeSyncNeeded() bool {
	built, err := builtTime()
	if err != nil {
		timesyncLogger.Warn().Err(err).Msg("built timestamp is not usable, time sync is needed")
		return true
	}

	now := time.Now()
	if now.Before(built) {
		timesyncLogger.Warn().
			Str("built_time", built.Format(time.RFC3339)).
			Str("now", now.Format(time.RFC3339)).
			Msg("system time is behind the built time, time sync is needed")
		return true
	}

	return false
}

func initTimeSync() {
	timeSync = timesync.NewTimeSync(&timesync.TimeSyncOptions{
		Logger:        timesyncLogger,
		NetworkConfig: config.NetworkConfig,
		PreCheckIPv4: func() (bool, error) {
			if !networkManager.IPv4Ready() {
				return false, nil
			}
			return true, nil
		},
		PreCheckIPv6: func() (bool, error) {
			if !networkManager.IPv6Ready() {
				return false, nil
			}
			return true, nil
		},
		PreCheckFunc: func() (bool, error) {
			if !networkManager.IsOnline() {
				return false, nil
			}
			return true, nil
		},
	})
}
