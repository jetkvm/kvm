import { type ReactNode, useEffect } from "react";

import DiagnosisCard from "@components/DiagnosisCard";
import { FailSafeModeOverlay } from "@components/FailSafeModeOverlay";
import {
  AudioPermissionBanner,
  LoadingConnectionOverlay,
  PointerLockBanner,
  RebootingOverlay,
  VideoBanners,
  VideoPausedOverlay,
} from "@components/VideoOverlay";
import { healthy } from "@/diagnosis/cases";
import { diagnose, type Facts } from "@/diagnosis/diagnose";

import { Case } from "../../Case";
import { VideoFrame as Screen } from "../../VideoFrame";

const noop = () => undefined;

function Diagnosis({ facts }: { facts: Partial<Facts> }) {
  return (
    <Screen>
      <DiagnosisCard diagnosis={diagnose({ ...healthy, ...facts })} onAction={noop} />
    </Screen>
  );
}

const realTimeout = window.setTimeout;

function Timers({ short }: { short: boolean }) {
  useEffect(() => {
    window.setTimeout = short
      ? (((handler: TimerHandler, delay?: number, ...rest: unknown[]) =>
          realTimeout(
            handler,
            delay === 30_000 ? 300 : delay,
            ...rest,
          )) as typeof window.setTimeout)
      : realTimeout;
  }, [short]);
  return null;
}

function ShortTimers({ children }: { children: ReactNode }) {
  return (
    <>
      <Timers short />
      {children}
      <Timers short={false} />
    </>
  );
}

export default function VideoOverlaysLab() {
  return (
    <div className="grid items-start gap-x-6 gap-y-8 lg:grid-cols-2">
      <Case title="Connecting" className="">
        <Screen>
          <LoadingConnectionOverlay show text="Connecting to the device" />
        </Screen>
      </Case>

      <Case title="Connecting, check in progress" className="">
        <Diagnosis facts={{ socketOpen: false, msWaiting: 2000 }} />
      </Case>

      <Case title="Waiting for video" className="">
        <Diagnosis
          facts={{
            receivingBytes: false,
            decodingFrames: false,
            videoPlaying: false,
            msWaiting: 2000,
          }}
        />
      </Case>

      <Case title="Connection failed" className="">
        <Diagnosis facts={{ socketOpen: false, httpReachable: false }} />
      </Case>

      <Case title="No HDMI signal" className="">
        <Diagnosis facts={{ hdmiState: "no_signal" }} />
      </Case>

      <Case title="HDMI signal out of range" className="">
        <Diagnosis facts={{ hdmiState: "out_of_range" }} />
      </Case>

      <Case title="Video paused" className="">
        <Screen>
          <VideoPausedOverlay
            show
            title="The video is paused"
            description="The device installs an update. The video starts again after that."
          />
        </Screen>
      </Case>

      <Case title="Rebooting" className="">
        <Screen>
          <RebootingOverlay show postRebootAction={null} />
        </Screen>
      </Case>

      <Case title="Reboot, no reconnect" className="">
        <ShortTimers>
          <Screen>
            <RebootingOverlay show postRebootAction={null} />
          </Screen>
        </ShortTimers>
      </Case>

      <Case title="Fail safe mode" className="">
        <Screen>
          <FailSafeModeOverlay reason="video" />
        </Screen>
      </Case>

      <Case title="Audio is blocked" className="">
        <Screen>
          <VideoBanners>
            <AudioPermissionBanner show onEnableAudio={noop} />
          </VideoBanners>
        </Screen>
      </Case>

      <Case title="Pointer lock offered in fullscreen" className="">
        <Screen>
          <VideoBanners>
            <PointerLockBanner show keyboard={false} onLock={noop} />
          </VideoBanners>
        </Screen>
      </Case>

      <Case title="Audio is blocked and pointer lock offered" className="">
        <Screen>
          <VideoBanners>
            <AudioPermissionBanner show onEnableAudio={noop} />
            <PointerLockBanner show keyboard={false} onLock={noop} />
          </VideoBanners>
        </Screen>
      </Case>
    </div>
  );
}
