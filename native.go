package kvm

import (
	"os"
	"time"

	"github.com/jetkvm/kvm/internal/diagnostics"
	"github.com/jetkvm/kvm/internal/framehub"
	"github.com/jetkvm/kvm/internal/native"
	"github.com/jetkvm/kvm/internal/sync"

	"github.com/Masterminds/semver/v3"
)

var (
	nativeInstance native.NativeInterface
	nativeCmdLock  = sync.Mutex{}

	// videoFrames fans native video frames out to in-process consumers
	// (screenshot/recording) independently of the WebRTC session.
	videoFrames framehub.Hub
)

func initNative(systemVersion *semver.Version, appVersion *semver.Version) {
	if failsafeModeActive {
		nativeInstance = &native.EmptyNativeInterface{}
		nativeLogger.Warn().Msg("failsafe mode active, using empty native interface")
		return
	}

	nativeLogger.Info().Msg("initializing native proxy")
	var err error
	nativeInstance, err = native.NewNativeProxy(native.NativeOptions{
		SystemVersion:        systemVersion,
		AppVersion:           appVersion,
		DisplayRotation:      config.GetDisplayRotation(),
		DefaultQualityFactor: config.VideoQualityFactor,
		MaxRestartAttempts:   config.NativeMaxRestart,
		OnNativeRestart: func() {
			configureDisplayOnNativeRestart()
			_ = reapplyHostDisplayAdvertisement("native_restarted")
			vncNativeRestarted()
		},
		OnVideoStateChange: func(state native.VideoState) {
			// The VNC screen is made from this state under the same lock.
			vncScreenMu.Lock()
			lastVideoState = state
			vncScreenMu.Unlock()
			triggerVideoStateUpdate()
			requestDisplayUpdate(false, "video_state_changed")
			vncScreenChanged()
		},
		OnIndevEvent: func(event string) {
			nativeLogger.Trace().Str("event", event).Msg("indev event received")
			wakeDisplay("indev_event")
		},
		OnRpcEvent: func(event string) {
			nativeCmdLock.Lock()
			defer nativeCmdLock.Unlock()

			nativeLogger.Trace().Str("event", event).Msg("rpc event received")
			switch event {
			case "resetConfig":
				nativeLogger.Info().Msg("Reset configuration request via native rpc event")
				err := resetConfig()
				if err != nil {
					nativeLogger.Warn().Err(err).Msg("error resetting config")
				}
				_ = rpcReboot(true)
			case "reboot":
				nativeLogger.Info().Msg("Reboot request via native rpc event")
				_ = rpcReboot(true)
			case "turnOnLocalAccess":
				nativeLogger.Info().Msg("Turn on local network access via native rpc event")
				go turnOnLocalAccessOnDisplay()
			default:
				nativeLogger.Warn().Str("event", event).Msg("unknown rpc event received")
			}
		},
		OnJPEGFrameBuffer: func(frame *native.FrameBuffer, _ time.Duration) {
			if server := vncServer.Load(); server != nil {
				server.PushJPEGFrame(frame)
			}
		},
		OnVideoFrameBuffer: func(frame *native.FrameBuffer, pts time.Duration, codec int) {
			// Capture taps the raw host video, ahead of any service-video override.
			if frame != nil {
				if codec == videoCodecH264 {
					videoFrames.Publish(frame.Data, pts)
				} else if captureHoldsVideo() {
					// The encoder switched codec under a recording; the clip
					// is cut short rather than mixing codecs.
					captureInterruptions.Add(1)
				}
			}
			vncPushVideoFrame(frame, codec)
			// Service video owns the track while it shows.
			if osServicesOwnsVideo() {
				return
			}
			session := currentSession
			if session == nil || session.VideoTrack == nil || codec != sessionVideoCodecType(session) {
				return
			}
			if _, _, err := session.writeVideoFrame(videoClockHardware, frame.Data, pts); err != nil {
				nativeLogger.Warn().Err(err).Msg("error writing sample")
			}
		},
		GetSessionInfo: func() diagnostics.SessionInfo {
			info := diagnostics.SessionInfo{
				ActiveSessions:    getActiveSessions(),
				HasCurrentSession: currentSession != nil,
			}
			if currentSession != nil {
				sessionInfo := currentSession.GetDiagnosticsInfo()
				info.ICEConnectionState = sessionInfo.ICEConnectionState
				info.SignalingState = sessionInfo.SignalingState
				info.ConnectionState = sessionInfo.ConnectionState
				info.DataChannels = sessionInfo.DataChannels
			}
			return info
		},
	})
	if err != nil {
		nativeLogger.Fatal().Err(err).Msg("failed to create native proxy")
	}

	if err := nativeInstance.Start(); err != nil {
		nativeLogger.Fatal().Err(err).Msg("failed to start native proxy")
	}
	go func() {
		_ = reapplyHostDisplayAdvertisement("native_started")
	}()

	if os.Getenv("JETKVM_CRASH_TESTING") == "1" {
		nativeInstance.DoNotUseThisIsForCrashTestingOnly()
	}
}
