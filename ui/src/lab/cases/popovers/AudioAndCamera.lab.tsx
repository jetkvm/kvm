import { useEffect, useState } from "react";

import { Button } from "@components/Button";
import HostMediaPopover, { HostMediaIcon } from "@components/popovers/HostMediaPopover";
import { syncUsbDevices } from "@components/UsbDeviceFixes";
import type { UsbDeviceConfig } from "@components/UsbDeviceSetting";
import { useRTCStore } from "@hooks/stores";
import { useHostMediaStore } from "@hooks/useHostMedia";
import { useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";

import { Case, Flow, type Play } from "../../Case";
import { click, holdRpc, pause, undo } from "../../play";

type Answer = "allow" | "blocked" | "missing" | "busy" | "wait";

interface Browser {
  secure?: boolean;
  session?: boolean;
  camera?: Answer;
  microphone?: Answer;
}

const errorNames: Record<Exclude<Answer, "allow" | "wait">, string> = {
  blocked: "NotAllowedError",
  missing: "NotFoundError",
  busy: "NotReadableError",
};

const inputs = (kind: MediaDeviceKind, labels: string[]) =>
  labels.map(
    (label, index) =>
      ({
        kind,
        label,
        deviceId: `${kind}-${index}`,
        groupId: "",
        toJSON: () => ({}),
      }) as MediaDeviceInfo,
  );

const cameras = inputs("videoinput", ["Desk Camera HD", "Studio Webcam"]);
const microphones = inputs("audioinput", ["Built-in Microphone", "USB Headset"]);

function picture() {
  const canvas = document.createElement("canvas");
  canvas.width = 640;
  canvas.height = 360;
  const context = canvas.getContext("2d")!;
  let frame = 0;
  const draw = (now: number) => {
    const sway = Math.sin(now / 900) * 12;
    context.fillStyle = "#334155";
    context.fillRect(0, 0, canvas.width, canvas.height);
    context.fillStyle = "#64748b";
    context.beginPath();
    context.ellipse(320 + sway, 400, 170, 130, 0, 0, 2 * Math.PI);
    context.fill();
    context.beginPath();
    context.arc(320 + sway, 170, 70, 0, 2 * Math.PI);
    context.fill();
    frame = requestAnimationFrame(draw);
  };
  frame = requestAnimationFrame(draw);
  undo.push(() => cancelAnimationFrame(frame));
  return canvas.captureStream(15);
}

function tone() {
  const context = new AudioContext();
  const pitch = context.createOscillator();
  const swell = context.createOscillator();
  const depth = context.createGain();
  const volume = context.createGain();
  const output = context.createMediaStreamDestination();
  pitch.frequency.value = 220;
  swell.frequency.value = 0.5;
  depth.gain.value = 0.15;
  volume.gain.value = 0.2;
  swell.connect(depth).connect(volume.gain);
  pitch.connect(volume).connect(output);
  pitch.start();
  swell.start();
  const resume = () => void context.resume();
  document.addEventListener("click", resume, true);
  undo.push(() => {
    document.removeEventListener("click", resume, true);
    void context.close();
  });
  return output.stream;
}

const answerWith =
  ({ camera, microphone }: Required<Pick<Browser, "camera" | "microphone">>) =>
  async (constraints: MediaStreamConstraints) => {
    const video = !!constraints.video;
    const answer = video ? camera : microphone;
    if (answer === "wait") return new Promise<MediaStream>(() => undefined);
    if (answer !== "allow") throw new DOMException("Lab browser", errorNames[answer]);
    const wanted = (video ? constraints.video : constraints.audio) as MediaTrackConstraints;
    const exact = (wanted.deviceId as { exact?: string } | undefined)?.exact;
    const deviceId = exact ?? (video ? cameras : microphones)[0].deviceId;
    const media = video ? picture() : tone();
    Object.defineProperty(media.getTracks()[0], "getSettings", { value: () => ({ deviceId }) });
    return media;
  };

function prepare({
  secure = true,
  session = true,
  camera = "allow",
  microphone = "allow",
}: Browser) {
  Object.defineProperty(navigator, "mediaDevices", {
    configurable: true,
    value: Object.assign(new EventTarget(), {
      getUserMedia: secure ? answerWith({ camera, microphone }) : undefined,
      enumerateDevices: async () => [...cameras, ...microphones],
    }),
  });
  undo.push(() => Reflect.deleteProperty(navigator, "mediaDevices"));
  useRTCStore.setState({ mediaStream: tone() });
  if (!session) return;
  const peer = new RTCPeerConnection();
  undo.push(() => peer.close());
  useRTCStore.setState({ peerConnection: peer });
  useHostMediaStore.setState({ audioSender: peer.addTransceiver("audio").sender });
}

function MediaPopover(browser: Browser) {
  useState(() => prepare(browser));
  const { send } = useJsonRpc();
  useEffect(() => {
    void send("getUsbDevices", {}, resp => {
      if (!("error" in resp)) syncUsbDevices(resp.result as UsbDeviceConfig);
    });
  }, [send]);
  return <HostMediaPopover />;
}

const steps =
  (...list: Play[]): Play =>
  async root => {
    for (const step of list) await step(root);
  };

const share =
  (row: "camera" | "microphone"): Play =>
  root =>
    click(root, m.host_media_share(), `[data-testid="host-media-${row}-share"]:not(:disabled)`);

const turnOnSpeaker: Play = root =>
  click(root, m.usb_device_turn_on(), '[data-testid="host-media-speaker-turn-on"]:not(:disabled)');

const hold =
  (method: string): Play =>
  () =>
    holdRpc(method);

const cameraFrames: Play = async () => {
  for (let tries = 0; tries < 80; tries++) {
    const { camera } = useHostMediaStore.getState();
    if (camera) {
      camera.stats.fps = 15;
      return;
    }
    await pause(50);
  }
  throw new Error("The camera did not start");
};

const shareBoth = steps(share("microphone"), share("camera"), cameraFrames);

function ActionBarButton({
  sound,
  sharing,
  share = true,
}: {
  sound: boolean;
  sharing: boolean;
  share?: boolean;
}) {
  return (
    <Button
      size="XS"
      theme="light"
      text={share ? m.action_bar_host_media() : m.host_media_audio_title()}
      LeadingIcon={({ className }) => (
        <HostMediaIcon className={className} sound={sound} sharing={sharing} />
      )}
    />
  );
}

export default function AudioAndCameraLab() {
  return (
    <Flow>
      <Case title="Everything off" scenario="media-off">
        <MediaPopover />
      </Case>

      <Case
        title="Turning on the speaker"
        scenario="media-off"
        play={steps(hold("setUsbDevices"), turnOnSpeaker)}
      >
        <MediaPopover />
      </Case>

      <Case title="USB devices do not fit" scenario="speaker-no-room" play={turnOnSpeaker}>
        <MediaPopover />
      </Case>

      <Case
        title="USB devices do not fit, no small fix"
        scenario="speaker-no-fix"
        play={turnOnSpeaker}
      >
        <MediaPopover />
      </Case>

      <Case title="USB devices did not start" scenario="media-failed">
        <MediaPopover />
      </Case>

      <Case title="Ready to share" scenario="media-ready">
        <MediaPopover />
      </Case>

      <Case title="Requested by the target computer" scenario="media-in-use">
        <MediaPopover />
      </Case>

      <Case
        title="Starting"
        scenario="media-ready"
        play={steps(share("microphone"), share("camera"))}
      >
        <MediaPopover camera="wait" microphone="wait" />
      </Case>

      <Case title="Shared, not in use" scenario="media-ready" play={shareBoth}>
        <MediaPopover />
      </Case>

      <Case title="Live" scenario="media-in-use" play={shareBoth}>
        <MediaPopover />
      </Case>

      <Case title="Muted on the target computer" scenario="media-muted" play={share("microphone")}>
        <MediaPopover />
      </Case>

      <Case
        title="Choose a camera"
        scenario="media-in-use"
        play={steps(share("camera"), cameraFrames, root =>
          click(root, cameras[0].label, '[data-testid="host-media-camera-device"]'),
        )}
      >
        <MediaPopover />
      </Case>

      <Case
        title="Blocked by the browser"
        scenario="media-ready"
        play={steps(share("microphone"), share("camera"))}
      >
        <MediaPopover camera="blocked" microphone="blocked" />
      </Case>

      <Case
        title="No camera, microphone in use"
        scenario="media-ready"
        play={steps(share("microphone"), share("camera"))}
      >
        <MediaPopover camera="missing" microphone="busy" />
      </Case>

      <Case title="No session" scenario="media-ready">
        <MediaPopover session={false} />
      </Case>

      <Case title="Page without HTTPS" scenario="media-ready">
        <MediaPopover secure={false} />
      </Case>

      <Case
        title="Switching to HTTPS"
        scenario="media-ready"
        play={steps(hold("getTLSState"), root => click(root, m.host_media_https_switch()))}
      >
        <MediaPopover secure={false} />
      </Case>

      <Case title="Action bar button">
        <ActionBarButton sound sharing={false} share={false} />
        <ActionBarButton sound sharing={false} />
        <ActionBarButton sound={false} sharing={false} />
        <ActionBarButton sound sharing />
        <ActionBarButton sound={false} sharing />
      </Case>
    </Flow>
  );
}
