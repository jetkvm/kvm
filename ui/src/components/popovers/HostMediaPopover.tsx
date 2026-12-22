import { LockIcon } from "@phosphor-icons/react/Lock";
import { SpeakerHighIcon } from "@phosphor-icons/react/SpeakerHigh";
import { SpeakerXIcon } from "@phosphor-icons/react/SpeakerX";
import { useCallback, useEffect, useRef, useState } from "react";

import { cx } from "@/cva.config";
import notifications from "@/notifications";
import { AudioLevel } from "@components/AudioLevel";
import { Button } from "@components/Button";
import { Panel } from "@components/Card";
import { Select } from "@components/Select";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { UsbDeviceFixes, useUsbDeviceSwitch } from "@components/UsbDeviceFixes";
import type { UsbDeviceConfig } from "@components/UsbDeviceSetting";
import { useRTCStore } from "@hooks/stores";
import {
  type HostCameraStream,
  type ShareError,
  mediaDevicesAvailable,
  useHostMediaStore,
} from "@hooks/useHostMedia";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";

export interface CameraState {
  enabled: boolean;
  active: boolean;
  streaming: boolean;
  width: number;
  height: number;
  fps: number;
}

export interface MicrophoneState {
  enabled: boolean;
  active: boolean;
  hostListening: boolean;
  muted: boolean;
}

export type AudioSource = "usb" | "hdmi";

export interface SpeakerState {
  usb: boolean;
  sound: boolean;
  source: AudioSource;
}

type MediaInput = "camera" | "microphone";
type UsbSwitch = ReturnType<typeof useUsbDeviceSwitch>;

export interface HostMediaViewProps {
  switching: MediaInput | "speaker" | null;
  secure: boolean;
  securing: boolean;
  session: boolean;
  speaker: SpeakerState | null;
  speakerTrack: MediaStreamTrack | null;
  cameraState: CameraState | null;
  cameraStream: HostCameraStream;
  camera: { media: MediaStream; stats: { fps: number } } | null;
  cameraDevices: MediaDeviceInfo[];
  cameraDeviceId: string | null;
  cameraError: ShareError | null;
  cameraStarting: boolean;
  microphoneState: MicrophoneState | null;
  microphoneReady: boolean;
  microphone: MediaStreamTrack | null;
  microphoneDevices: MediaDeviceInfo[];
  microphoneDeviceId: string | null;
  microphoneError: ShareError | null;
  microphoneStarting: boolean;
  usb: Pick<UsbSwitch, "busy" | "choice" | "choose" | "dismiss">;
  onSecure: () => void;
  onSpeaker: (on: boolean) => void;
  onAudioSource: (source: AudioSource) => void;
  onTurnOn: (device: MediaInput) => void;
  onShareCamera: (deviceId?: string) => void;
  onStopCamera: () => void;
  onShareMicrophone: (deviceId?: string) => void;
  onStopMicrophone: () => void;
}

type Tone = "off" | "wait" | "live" | "error";

interface Status {
  tone: Tone;
  status: string;
  help?: string;
}

const dots: Record<Tone, string> = {
  off: "bg-line-strong",
  wait: "bg-amber-500",
  live: "bg-green-500",
  error: "bg-red-500",
};

export function HostMediaIcon({
  className,
  sound,
  sharing,
}: {
  className: string | undefined;
  sound: boolean | null;
  sharing: boolean;
}) {
  const Speaker = sound === false ? SpeakerXIcon : SpeakerHighIcon;
  return (
    <>
      <Speaker className={className} />
      <div className={cx(className, "h-2 w-2 rounded-full bg-red-600", { hidden: !sharing })} />
    </>
  );
}

function Row({
  testId,
  title,
  tone,
  status,
  help,
  action,
  children,
}: Status & {
  testId: string;
  title: string;
  action?: React.ReactNode;
  children?: React.ReactNode;
}) {
  return (
    <div className="space-y-3 px-4 py-3" data-testid={testId}>
      <div className="flex items-center justify-between gap-x-3">
        <div className="min-w-0 space-y-0.5">
          <div className="text-[13px] leading-5 font-medium text-ink">{title}</div>
          <div
            className={cx(
              "flex items-center gap-x-1.5 text-[12.5px] leading-[18px]",
              tone === "error" ? "text-danger-ink" : "text-ink-muted",
            )}
          >
            <span className={cx("size-1.5 shrink-0 rounded-full", dots[tone])} />
            <span data-testid={`${testId}-status`}>{status}</span>
          </div>
          {help && <div className="pl-3 text-[12.5px] leading-[18px] text-ink-muted">{help}</div>}
        </div>
        <div className="shrink-0">{action}</div>
      </div>
      {children}
    </div>
  );
}

function DevicePicker({
  devices,
  value,
  onChange,
  testId,
}: {
  devices: MediaDeviceInfo[];
  value: string | null;
  onChange: (deviceId: string) => void;
  testId: string;
}) {
  if (devices.length < 2) return null;
  return (
    <Select
      size="SM"
      fullWidth
      data-testid={testId}
      value={value ?? ""}
      onChange={next => onChange(next)}
      options={devices.map((d, i) => ({
        value: d.deviceId,
        label: d.label || `${i + 1}`,
      }))}
    />
  );
}

function Preview({ media }: { media: MediaStream }) {
  const video = useRef<HTMLVideoElement>(null);
  useEffect(() => {
    if (video.current) video.current.srcObject = media;
  }, [media]);
  return (
    <video
      ref={video}
      autoPlay
      muted
      playsInline
      className="aspect-video w-full -scale-x-100 rounded-lg bg-black object-cover"
    />
  );
}

function errorStatus(error: ShareError, notFound: string): Status {
  if (error === "blocked") {
    return {
      tone: "error",
      status: m.host_media_error_blocked(),
      help: m.host_media_error_blocked_help(),
    };
  }
  if (error === "not-found") return { tone: "error", status: notFound };
  if (error === "busy") return { tone: "error", status: m.host_media_error_busy() };
  return { tone: "error", status: m.host_media_error_failed() };
}

function shareStatus(shared: boolean, used: boolean, live: string, muted = false): Status {
  if (shared && used && muted) return { tone: "wait", status: m.host_media_status_muted() };
  if (shared && used) return { tone: "live", status: live };
  if (shared) return { tone: "wait", status: m.host_media_status_idle() };
  if (used) return { tone: "wait", status: m.host_media_status_requested() };
  return { tone: "off", status: m.host_media_status_not_shared() };
}

const startingStatus = (): Status => ({ tone: "wait", status: m.host_media_status_starting() });

function ShareButton({
  testId,
  shared,
  starting,
  disabled,
  onShare,
  onStop,
}: {
  testId: string;
  shared: boolean;
  starting: boolean;
  disabled: boolean;
  onShare: () => void;
  onStop: () => void;
}) {
  return shared ? (
    <Button
      size="XS"
      theme="light"
      text={m.host_media_stop()}
      data-testid={`${testId}-stop`}
      onClick={onStop}
    />
  ) : (
    <Button
      size="XS"
      theme="primary"
      text={m.host_media_share()}
      data-testid={`${testId}-share`}
      disabled={disabled || starting}
      loading={starting}
      onClick={onShare}
    />
  );
}

function SpeakerRow({
  speaker,
  speakerTrack,
  usb,
  switching,
  onSpeaker,
  onAudioSource,
}: HostMediaViewProps) {
  if (!speaker) return null;
  const on = speaker.sound && (speaker.source === "hdmi" || speaker.usb);
  const status: Status = on
    ? { tone: "live", status: m.host_media_status_on() }
    : switching === "speaker"
      ? startingStatus()
      : { tone: "off", status: m.host_media_status_off() };
  return (
    <Row
      testId="host-media-speaker"
      title={m.host_media_speaker()}
      {...status}
      action={
        <Button
          size="XS"
          theme="light"
          text={on ? m.usb_device_turn_off() : m.usb_device_turn_on()}
          data-testid={on ? "host-media-speaker-turn-off" : "host-media-speaker-turn-on"}
          disabled={usb.busy || !!usb.choice}
          loading={switching === "speaker"}
          onClick={() => onSpeaker(!on)}
        />
      }
    >
      <Select
        size="SM"
        fullWidth
        data-testid="host-media-speaker-source"
        disabled={usb.busy || !!usb.choice}
        value={speaker.source}
        onChange={next => onAudioSource(next as AudioSource)}
        options={[
          { value: "usb", label: "USB (UAC)" },
          { value: "hdmi", label: "HDMI" },
        ]}
      />
      {on && speakerTrack && (
        <AudioLevel
          track={speakerTrack}
          label={m.host_media_speaker()}
          testId="host-media-speaker-level"
        />
      )}
    </Row>
  );
}

function InactiveInputRow({
  device,
  title,
  enabled,
  switching,
  usb,
  onTurnOn,
}: Pick<HostMediaViewProps, "switching" | "usb" | "onTurnOn"> & {
  device: MediaInput;
  title: string;
  enabled: boolean;
}) {
  const testId = `host-media-${device}`;
  if (enabled) {
    return <Row testId={testId} title={title} tone="error" status={m.host_media_error_failed()} />;
  }
  const starting = switching === device;
  return (
    <Row
      testId={testId}
      title={title}
      tone={starting ? "wait" : "off"}
      status={starting ? m.host_media_status_starting() : m.host_media_status_off()}
      action={
        <Button
          size="XS"
          theme="light"
          text={m.usb_device_turn_on()}
          data-testid={`${testId}-turn-on`}
          disabled={usb.busy || !!usb.choice}
          loading={starting}
          onClick={() => onTurnOn(device)}
        />
      }
    />
  );
}

function MicrophoneRow(props: HostMediaViewProps) {
  const { microphoneState: state, microphone, microphoneError: error } = props;
  const shared = !!microphone;
  const testId = "host-media-microphone";
  const title = m.host_media_microphone();
  if (!state) return null;
  if (!state.active && !shared) {
    return (
      <InactiveInputRow {...props} device="microphone" title={title} enabled={state.enabled} />
    );
  }
  if (!props.secure) {
    return (
      <Row testId={testId} title={title} tone="off" status={m.host_media_status_needs_https()} />
    );
  }
  const starting = props.microphoneStarting && !shared;
  const status = starting
    ? startingStatus()
    : error
      ? errorStatus(error, m.host_media_error_microphone_not_found())
      : shareStatus(shared, state.hostListening, m.host_media_status_live(), state.muted);
  return (
    <Row
      testId={testId}
      title={title}
      {...status}
      action={
        <ShareButton
          testId={testId}
          shared={shared}
          starting={starting}
          disabled={!props.microphoneReady}
          onShare={() => props.onShareMicrophone()}
          onStop={props.onStopMicrophone}
        />
      }
    >
      {shared && (
        <DevicePicker
          devices={props.microphoneDevices}
          value={props.microphoneDeviceId}
          onChange={props.onShareMicrophone}
          testId="host-media-microphone-device"
        />
      )}
      {microphone && (
        <AudioLevel track={microphone} label={title} testId="host-media-microphone-level" />
      )}
    </Row>
  );
}

function CameraRow(props: HostMediaViewProps) {
  const { cameraState: state, cameraStream, camera, cameraError: error } = props;
  const testId = "host-media-camera";
  const title = m.host_media_camera();
  if (!state) return null;
  if (!state.active && !camera) {
    return <InactiveInputRow {...props} device="camera" title={title} enabled={state.enabled} />;
  }
  if (!props.secure) {
    return (
      <Row testId={testId} title={title} tone="off" status={m.host_media_status_needs_https()} />
    );
  }
  const starting = props.cameraStarting && !camera;
  const status = starting
    ? startingStatus()
    : error
      ? errorStatus(error, m.host_media_error_camera_not_found())
      : shareStatus(
          !!camera,
          state.streaming || cameraStream.streaming,
          m.host_media_camera_live({
            width: state.width || cameraStream.width,
            height: state.height || cameraStream.height,
            fps: Math.round(camera?.stats.fps ?? 0),
          }),
        );
  return (
    <Row
      testId={testId}
      title={title}
      {...status}
      action={
        <ShareButton
          testId={testId}
          shared={!!camera}
          starting={starting}
          disabled={!props.session}
          onShare={() => props.onShareCamera()}
          onStop={props.onStopCamera}
        />
      }
    >
      {camera && (
        <>
          <DevicePicker
            devices={props.cameraDevices}
            value={props.cameraDeviceId}
            onChange={props.onShareCamera}
            testId="host-media-camera-device"
          />
          <Preview media={camera.media} />
        </>
      )}
    </Row>
  );
}

function SecureSwitch({ securing, onSecure }: HostMediaViewProps) {
  return (
    <div
      className="flex items-center justify-between gap-x-3 rounded-xl bg-surface px-4 py-3"
      data-testid="host-media-https"
    >
      <div className="flex items-start gap-x-2.5">
        <LockIcon className="mt-0.5 size-4 shrink-0 text-ink-muted" />
        <div className="space-y-0.5">
          <div className="text-[13px] leading-5 font-medium text-ink">
            {m.host_media_https_title()}
          </div>
          <div className="text-[12.5px] leading-[18px] text-ink-muted">
            {m.host_media_https_description()}
          </div>
        </div>
      </div>
      <Button
        size="XS"
        theme="primary"
        text={m.host_media_https_switch()}
        data-testid="host-media-https-switch"
        className="shrink-0"
        disabled={securing}
        loading={securing}
        onClick={onSecure}
      />
    </div>
  );
}

export function HostMediaView(props: HostMediaViewProps) {
  const needsHttps = !props.secure && (props.cameraState?.active || props.microphoneState?.active);
  return (
    <Panel>
      <div data-stagger className="space-y-4 p-4" data-testid="host-media-popover">
        <SettingsPageHeader title={m.host_media_title()} description={m.host_media_description()} />
        <div className="divide-y divide-line rounded-xl bg-surface empty:hidden">
          <SpeakerRow {...props} />
          <MicrophoneRow {...props} />
          <CameraRow {...props} />
        </div>
        {needsHttps && <SecureSwitch {...props} />}
        <UsbDeviceFixes usb={props.usb} />
      </div>
    </Panel>
  );
}

function useDevicePoll() {
  const { send } = useJsonRpc();
  const [camera, setCamera] = useState<CameraState | null>(null);
  const [microphone, setMicrophone] = useState<MicrophoneState | null>(null);
  const poll = useCallback(() => {
    send("getCameraState", {}, (resp: JsonRpcResponse) => {
      if ("result" in resp) setCamera(resp.result as CameraState);
    });
    send("getMicrophoneState", {}, (resp: JsonRpcResponse) => {
      if ("result" in resp) setMicrophone(resp.result as MicrophoneState);
    });
  }, [send]);
  useEffect(() => {
    poll();
    const timer = setInterval(poll, 1000);
    return () => clearInterval(timer);
  }, [poll]);
  return { camera, microphone, poll };
}

function useSpeaker() {
  const { send } = useJsonRpc();
  const [usb, setUsb] = useState<boolean | null>(null);
  const [source, setSource] = useState<AudioSource>("usb");
  const sound = useHostMediaStore(s => s.speakerSound);
  const load = useCallback(() => {
    send("getUsbDevices", {}, (resp: JsonRpcResponse) => {
      if ("result" in resp) setUsb((resp.result as UsbDeviceConfig).audio !== false);
    });
    send("getAudioConfig", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      const cfg = resp.result as { enabled: boolean; source?: AudioSource };
      useHostMediaStore.getState().setSpeakerSound(cfg.enabled);
      setSource(cfg.source === "hdmi" ? "hdmi" : "usb");
    });
  }, [send]);
  useEffect(load, [load]);
  return { speaker: usb === null || sound === null ? null : { usb, sound, source }, reload: load };
}

function useInputDevices(kind: MediaDeviceKind, refresh: unknown) {
  const [devices, setDevices] = useState<MediaDeviceInfo[]>([]);
  useEffect(() => {
    if (!mediaDevicesAvailable()) return;
    const load = () =>
      void navigator.mediaDevices
        .enumerateDevices()
        .then(all => setDevices(all.filter(d => d.kind === kind && d.deviceId)));
    load();
    navigator.mediaDevices.addEventListener("devicechange", load);
    return () => navigator.mediaDevices.removeEventListener("devicechange", load);
  }, [kind, refresh]);
  return devices;
}

const HTTPS_START_MS = 1000;
const httpsModes = ["self-signed", "custom"];

function useSecureSwitch() {
  const { send } = useJsonRpc();
  const [securing, setSecuring] = useState(false);
  const fail = useCallback((resp: JsonRpcResponse) => {
    setSecuring(false);
    if ("error" in resp) {
      notifications.error(
        m.access_failed_update_tls({ error: resp.error.data || m.unknown_error() }),
      );
    }
  }, []);
  const open = useCallback((delay: number) => {
    const { host, pathname, search } = window.location;
    setTimeout(() => window.location.assign(`https://${host}${pathname}${search}`), delay);
  }, []);
  const onSecure = useCallback(() => {
    setSecuring(true);
    send("getTLSState", {}, (state: JsonRpcResponse) => {
      if ("error" in state) return fail(state);
      if (httpsModes.includes((state.result as { mode: string }).mode)) return open(0);
      send("setTLSState", { state: { mode: "self-signed" } }, (resp: JsonRpcResponse) => {
        if ("error" in resp) return fail(resp);
        open(HTTPS_START_MS);
      });
    });
  }, [send, fail, open]);
  return { securing, onSecure };
}

export default function HostMediaPopover() {
  const { send } = useJsonRpc();
  const { camera: cameraState, microphone: microphoneState, poll } = useDevicePoll();
  const { speaker, reload } = useSpeaker();
  const { securing, onSecure } = useSecureSwitch();
  const peerConnection = useRTCStore(s => s.peerConnection);
  const speakerTrack = useRTCStore(s => s.mediaStream?.getAudioTracks()[0] ?? null);
  const media = useHostMediaStore();
  const cameraDevices = useInputDevices("videoinput", media.camera);
  const microphoneDevices = useInputDevices("audioinput", media.microphone);
  const [, setTick] = useState(0);
  const soundAfterUsb = useRef(false);
  const [switching, setSwitching] = useState<HostMediaViewProps["switching"]>(null);
  const [soundBusy, setSoundBusy] = useState(false);

  useEffect(() => {
    if (!media.camera) return;
    const timer = setInterval(() => setTick(t => t + 1), 1000);
    return () => clearInterval(timer);
  }, [media.camera]);

  const setAudioConfig = useCallback(
    (params: { enabled: boolean; source?: AudioSource }) => {
      setSoundBusy(true);
      void send("setAudioConfig", { params }, (resp: JsonRpcResponse) => {
        setSoundBusy(false);
        if ("error" in resp) {
          notifications.error(resp.error.data || m.unknown_error());
          return;
        }
        reload();
      }).then(sent => {
        if (!sent) setSoundBusy(false);
      });
    },
    [send, reload],
  );

  const onUsbApplied = useCallback(() => {
    reload();
    poll();
    if (!soundAfterUsb.current) return;
    soundAfterUsb.current = false;
    setAudioConfig({ enabled: true });
  }, [reload, poll, setAudioConfig]);
  const usb = useUsbDeviceSwitch(onUsbApplied);

  const onSpeaker = useCallback(
    (on: boolean) => {
      setSwitching("speaker");
      if (!on || speaker?.source === "hdmi" || speaker?.usb) {
        return setAudioConfig({ enabled: on });
      }
      soundAfterUsb.current = true;
      usb.request({ audio: true });
    },
    [speaker, setAudioConfig, usb],
  );

  const onAudioSource = useCallback(
    (source: AudioSource) => {
      setSwitching("speaker");
      setAudioConfig({ enabled: speaker?.sound ?? false, source });
    },
    [speaker, setAudioConfig],
  );

  const busy = usb.busy || soundBusy;
  return (
    <HostMediaView
      switching={busy ? switching : null}
      secure={mediaDevicesAvailable()}
      securing={securing}
      session={!!peerConnection}
      speaker={speaker}
      speakerTrack={speakerTrack}
      cameraState={cameraState}
      cameraStream={media.cameraStream}
      camera={media.camera}
      cameraDevices={cameraDevices}
      cameraDeviceId={media.cameraDeviceId}
      cameraError={media.cameraError}
      cameraStarting={media.cameraStarting}
      microphoneState={microphoneState}
      microphoneReady={!!media.audioSender}
      microphone={media.microphone?.getAudioTracks()[0] ?? null}
      microphoneDevices={microphoneDevices}
      microphoneDeviceId={media.microphoneDeviceId}
      microphoneError={media.microphoneError}
      microphoneStarting={media.microphoneStarting}
      usb={{ ...usb, busy }}
      onSecure={onSecure}
      onSpeaker={onSpeaker}
      onAudioSource={onAudioSource}
      onTurnOn={device => {
        setSwitching(device);
        soundAfterUsb.current = false;
        usb.request({ [device]: true });
      }}
      onShareCamera={deviceId => {
        if (peerConnection) void media.startCamera(peerConnection, deviceId);
      }}
      onStopCamera={media.stopCamera}
      onShareMicrophone={deviceId => void media.startMicrophone(deviceId)}
      onStopMicrophone={media.stopMicrophone}
    />
  );
}
