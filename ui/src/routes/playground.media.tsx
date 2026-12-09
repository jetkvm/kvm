import { useEffect, useMemo } from "react";
import { Link, useSearchParams } from "react-router";
import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";

import { Button } from "@components/Button";
import HostMediaPopover, {
  HostMediaIcon,
  type HostMediaRow,
  HostMediaView,
  type HostMediaViewProps,
} from "@components/popovers/HostMediaPopover";
import type { UsbDeviceChange, UsbDeviceFix, UsbDeviceSet } from "@components/UsbDeviceFixes";
import { UsbDeviceSetting, type UsbDeviceConfig } from "@components/UsbDeviceSetting";
import { useRTCStore } from "@hooks/stores";
import { type ShareError, shareError, useHostMediaStore } from "@hooks/useHostMedia";
import { cx } from "@/cva.config";
import { m } from "@localizations/messages.js";

interface Device {
  usb: UsbDeviceConfig;
  osServices: boolean;
  sound: boolean;
  https: boolean;
  cameraFault: boolean;
  targetCamera: boolean;
  targetMicrophone: boolean;
  targetMutes: boolean;
}

interface Browser {
  secure: boolean;
  session: boolean;
  blockCamera: boolean;
  blockMicrophone: boolean;
}

interface Shared {
  camera: boolean;
  microphone: boolean;
  cameraError: ShareError | null;
  microphoneError: ShareError | null;
  cameraStarting: boolean;
  microphoneStarting: boolean;
}

interface Case {
  id: string;
  name: string;
  device: Device;
  browser: Browser;
  shared: Shared;
  turnOn?: "camera" | "microphone";
  switching?: HostMediaRow;
}

const factoryUsb: UsbDeviceConfig = {
  keyboard: true,
  absolute_mouse: true,
  relative_mouse: false,
  mass_storage: true,
  serial_console: false,
  audio: true,
  camera: false,
  microphone: false,
};
const baseUsb: UsbDeviceConfig = { ...factoryUsb, camera: true, microphone: true };
const devicesOff = { camera: false, microphone: false };

function define(
  id: string,
  name: string,
  change: {
    usb?: Partial<UsbDeviceConfig>;
    device?: Partial<Omit<Device, "usb">>;
    browser?: Partial<Browser>;
    shared?: Partial<Shared>;
    turnOn?: Case["turnOn"];
    switching?: HostMediaRow;
  } = {},
): Case {
  return {
    id,
    name,
    turnOn: change.turnOn,
    switching: change.switching,
    device: {
      usb: { ...baseUsb, ...change.usb },
      osServices: false,
      sound: true,
      https: true,
      cameraFault: false,
      targetCamera: false,
      targetMicrophone: false,
      targetMutes: false,
      ...change.device,
    },
    browser: {
      secure: true,
      session: true,
      blockCamera: false,
      blockMicrophone: false,
      ...change.browser,
    },
    shared: {
      camera: false,
      microphone: false,
      cameraError: null,
      microphoneError: null,
      cameraStarting: false,
      microphoneStarting: false,
      ...change.shared,
    },
  };
}

const targetUsesBoth = { targetCamera: true, targetMicrophone: true };
const sharesBoth = { camera: true, microphone: true };

const cases: Case[] = [
  define("factory", "Factory settings", { usb: devicesOff, device: { sound: false } }),
  define("devices-off", "Microphone and camera off", { usb: devicesOff }),
  define("turning-on", "After Turn on: the camera starts", {
    usb: devicesOff,
    switching: "camera",
  }),
  define("no-room", "After Turn on: camera, microphone and OS Services do not fit", {
    usb: { camera: false },
    device: { osServices: true },
    turnOn: "camera",
  }),
  define("turn-on-fix", "After Turn on: camera without mass storage or speaker", {
    usb: { ...devicesOff, mass_storage: false, audio: false },
    device: { sound: false },
    turnOn: "camera",
  }),
  define("camera-failed", "USB camera did not start", { device: { cameraFault: true } }),
  define("ready", "Not shared"),
  define("starting", "After Share: the browser opens the microphone and camera", {
    shared: { cameraStarting: true, microphoneStarting: true },
  }),
  define("target-waits", "Not shared, target apps have both open", { device: targetUsesBoth }),
  define("shared-idle", "Shared, no target app uses them", { shared: sharesBoth }),
  define("live", "Shared, target apps use both", { device: targetUsesBoth, shared: sharesBoth }),
  define("muted", "Shared, the target computer mutes the microphone", {
    device: { ...targetUsesBoth, targetMutes: true },
    shared: sharesBoth,
  }),
  define("camera-only", "Camera live, microphone off", {
    usb: { microphone: false },
    device: { targetCamera: true },
    shared: { camera: true },
  }),
  define("sound-off", "Speaker sound off", { device: { sound: false } }),
  define("speaker-off", "USB speaker off", { usb: { audio: false }, device: { sound: false } }),
  define("blocked", "Browser blocked the permission", {
    browser: { blockCamera: true, blockMicrophone: true },
    shared: { cameraError: "blocked", microphoneError: "blocked" },
  }),
  define("not-found", "No camera, microphone busy", {
    shared: { cameraError: "not-found", microphoneError: "busy" },
  }),
  define("no-session", "No session", { browser: { session: false } }),
  define("insecure", "Page without HTTPS", {
    device: { https: false },
    browser: { secure: false },
  }),
  define("insecure-off", "Page without HTTPS, devices off", {
    usb: devicesOff,
    device: { https: false },
    browser: { secure: false },
  }),
];

const IN_ENDPOINTS = 9;
const unreliableEndpoint = (n: number) => n === 6 || n === 8;

type EndpointUse = "data" | "idle";
type Movable = "camera" | "audio" | "serial_console";

interface Gadget {
  usb: UsbDeviceConfig;
  osServices: boolean;
}

function audioEndpoints(usb: UsbDeviceConfig, status: boolean): EndpointUse[] {
  return [...(status ? ["idle" as const] : []), ...(usb.microphone ? ["data" as const] : [])];
}

function movableEndpoints(key: Movable, usb: UsbDeviceConfig, status: boolean): EndpointUse[] {
  if (key === "camera") return usb.camera ? ["idle", "data"] : [];
  if (key === "serial_console") return usb.serial_console ? ["data", "idle"] : [];
  return usb.audio || usb.microphone ? audioEndpoints(usb, status) : [];
}

function permutations<T>(keys: T[]): T[][] {
  if (keys.length <= 1) return [keys];
  return keys.flatMap((key, i) =>
    permutations([...keys.slice(0, i), ...keys.slice(i + 1)]).map(rest => [key, ...rest]),
  );
}

function usedEndpoints(
  { usb, osServices }: Gadget,
  status: boolean,
  order: Movable[],
  serialOnUnreliable: boolean,
) {
  const functions: { key: string; in: EndpointUse[] }[] = [
    ...(["keyboard", "absolute_mouse", "relative_mouse"] as const)
      .filter(key => usb[key])
      .map(key => ({ key, in: ["data" as const] })),
    { key: "wake_hid", in: ["data"] },
    ...(usb.mass_storage ? [{ key: "mass_storage", in: ["data" as const] }] : []),
    ...order.map(key => ({ key, in: movableEndpoints(key, usb, status) })),
    ...(osServices ? [{ key: "os_services", in: ["data" as const] }] : []),
  ];
  let next = 1;
  for (const f of functions) {
    if (f.key === "os_services" && unreliableEndpoint(next)) next++;
    for (const use of f.in) {
      const allowed = serialOnUnreliable && f.key === "serial_console";
      if (use === "data" && unreliableEndpoint(next) && !allowed) return null;
      next++;
    }
  }
  return next - 1 <= IN_ENDPOINTS ? next - 1 : null;
}

function planEndpoints(gadget: Gadget) {
  const { usb } = gadget;
  if (usb.absolute_mouse && usb.relative_mouse) return null;
  for (const status of usb.audio || usb.microphone ? [false, true] : [false]) {
    const movable = (["camera", "audio", "serial_console"] as const).filter(
      key => movableEndpoints(key, usb, status).length > 0,
    );
    const orders = permutations<Movable>(movable);
    for (const serialOnUnreliable of [false, true]) {
      for (const order of orders) {
        const used = usedEndpoints(gadget, status, order, serialOnUnreliable);
        if (used !== null) return used;
      }
    }
  }
  return null;
}

const deviceSwitches: { device: keyof UsbDeviceConfig; mayTurnOn: boolean }[] = [
  { device: "mass_storage", mayTurnOn: true },
  { device: "serial_console", mayTurnOn: false },
  { device: "relative_mouse", mayTurnOn: false },
  { device: "absolute_mouse", mayTurnOn: false },
  { device: "audio", mayTurnOn: true },
  { device: "microphone", mayTurnOn: false },
  { device: "camera", mayTurnOn: false },
];

function combinations(n: number, size: number): number[][] {
  if (size === 0) return [[]];
  const out: number[][] = [];
  for (let first = 0; first + size <= n; first++) {
    for (const rest of combinations(n - first - 1, size - 1)) {
      out.push([first, ...rest.map(r => first + 1 + r)]);
    }
  }
  return out;
}

function deviceSetFixes(gadget: Gadget, keep: string[]): UsbDeviceFix[] {
  const toggles: UsbDeviceChange[] = deviceSwitches
    .filter(s => !keep.includes(s.device) && (gadget.usb[s.device] || s.mayTurnOn))
    .map(s => ({ device: s.device, enabled: !gadget.usb[s.device] }));
  if (gadget.osServices && !keep.includes("os_services")) {
    toggles.push({ device: "os_services", enabled: false });
  }
  for (let size = 1; size <= 3; size++) {
    const fixes = combinations(toggles.length, size)
      .map(picked => picked.map(i => toggles[i]))
      .filter(fix => {
        const changed = { usb: { ...gadget.usb }, osServices: gadget.osServices };
        for (const c of fix) {
          if (c.device === "os_services") changed.osServices = c.enabled;
          else changed.usb[c.device] = c.enabled;
        }
        return planEndpoints(changed) !== null;
      });
    if (fixes.length > 0) return fixes;
  }
  return [];
}

function gadgetOf(set: UsbDeviceSet, osServices: boolean): Gadget {
  const { os_services, ...usb } = set;
  return { usb, osServices: os_services ?? osServices };
}

function checkUsbDevices(gadget: Gadget, keep: string[]) {
  if (planEndpoints(gadget) !== null) return { fits: true, fixes: [] };
  return { fits: false, fixes: deviceSetFixes(gadget, keep) };
}

function effectiveUsb(device: Device): UsbDeviceConfig {
  const usb = { ...device.usb, camera: device.usb.camera && !device.cameraFault };
  const fits = () => planEndpoints({ usb, osServices: device.osServices }) !== null;
  if (!fits()) usb.camera = false;
  if (!fits()) usb.microphone = false;
  return usb;
}

const cameraState = (device: Device) => {
  const active = effectiveUsb(device).camera;
  const streaming = active && device.targetCamera;
  return {
    enabled: device.usb.camera,
    active,
    streaming,
    width: streaming ? 1280 : 0,
    height: streaming ? 720 : 0,
    fps: streaming ? 30 : 0,
  };
};

const microphoneState = (device: Device) => {
  const active = effectiveUsb(device).microphone;
  const hostListening = active && device.targetMicrophone;
  return {
    enabled: device.usb.microphone,
    active,
    hostListening,
    muted: hostListening && device.targetMutes,
  };
};

const soundOn = (device: Device) => device.usb.audio && device.sound;

const inputs = (kind: MediaDeviceKind, labels: string[]) =>
  labels.map((label, i) => ({ kind, label, deviceId: `${kind}-${i}`, groupId: "" }));
const cameras = inputs("videoinput", ["FaceTime HD Camera", "Logitech BRIO"]) as MediaDeviceInfo[];
const microphones = inputs("audioinput", [
  "MacBook Pro Microphone",
  "AirPods Pro",
]) as MediaDeviceInfo[];
const cameraStats = { fps: 10, lastBytes: 26_000, latencyMs: 92 };
const idleStream = { streaming: false, width: 0, height: 0, fps: 0, maxSize: 0, budget: 0 };

let testPicture: MediaStream | null = null;
function picture() {
  if (testPicture) return testPicture;
  const canvas = document.createElement("canvas");
  canvas.width = 640;
  canvas.height = 360;
  const context = canvas.getContext("2d")!;
  const draw = () => {
    const t = performance.now() / 1000;
    context.fillStyle = "#334155";
    context.fillRect(0, 0, canvas.width, canvas.height);
    context.fillStyle = "#38bdf8";
    context.beginPath();
    context.arc(320 + 200 * Math.sin(t), 180 + 80 * Math.cos(t * 1.3), 60, 0, 2 * Math.PI);
    context.fill();
    requestAnimationFrame(draw);
  };
  draw();
  testPicture = canvas.captureStream(15);
  return testPicture;
}

let testSound: MediaStream | null = null;
function sound() {
  if (testSound) return testSound;
  const context = new AudioContext();
  const tone = context.createOscillator();
  const swell = context.createOscillator();
  const depth = context.createGain();
  const volume = context.createGain();
  const output = context.createMediaStreamDestination();
  tone.frequency.value = 440;
  swell.frequency.value = 0.4;
  depth.gain.value = 0.2;
  volume.gain.value = 0.2;
  swell.connect(depth).connect(volume.gain);
  tone.connect(volume).connect(output);
  tone.start();
  swell.start();
  document.addEventListener("pointerdown", () => void context.resume(), { once: true });
  testSound = output.stream;
  return testSound;
}
const soundTrack = () => sound().getAudioTracks()[0];

type Camera = ReturnType<typeof useHostMediaStore.getState>["camera"];
const fakeCamera = () => ({ media: picture(), stats: cameraStats }) as unknown as Camera;

function staticProps({ device, browser, shared, turnOn, switching }: Case): HostMediaViewProps {
  const wanted = turnOn ? { ...device.usb, [turnOn]: true } : device.usb;
  const check = checkUsbDevices(
    { usb: wanted, osServices: device.osServices },
    turnOn ? [turnOn] : [],
  );
  const nothing = () => undefined;
  return {
    secure: browser.secure,
    securing: false,
    session: browser.session,
    speaker: { usb: device.usb.audio, sound: soundOn(device) },
    speakerTrack: soundTrack(),
    cameraState: cameraState(device),
    cameraStream: idleStream,
    camera: shared.camera ? { media: picture(), stats: cameraStats } : null,
    cameraDevices: cameras,
    cameraDeviceId: cameras[0].deviceId,
    cameraError: shared.cameraError,
    cameraStarting: shared.cameraStarting,
    microphoneState: microphoneState(device),
    microphoneReady: browser.session,
    microphone: shared.microphone ? soundTrack() : null,
    microphoneDevices: microphones,
    microphoneDeviceId: microphones[0].deviceId,
    microphoneError: shared.microphoneError,
    microphoneStarting: shared.microphoneStarting,
    switching: switching ?? null,
    usb: {
      busy: !!switching,
      choice: check.fits ? null : { set: wanted, fixes: check.fixes },
      choose: nothing,
      dismiss: nothing,
    },
    onSecure: nothing,
    onSpeaker: nothing,
    onTurnOn: nothing,
    onShareCamera: nothing,
    onStopCamera: nothing,
    onShareMicrophone: nothing,
    onStopMicrophone: nothing,
  };
}

interface Lab {
  caseId: string | null;
  device: Device;
  browser: Browser;
  load: (c: Case) => void;
  setDevice: (change: Partial<Omit<Device, "usb">>) => void;
  setUsb: (change: Partial<UsbDeviceConfig>) => void;
  setBrowser: (change: Partial<Browser>) => void;
}

const useLab = create<Lab>()(
  persist(
    set => ({
      caseId: null,
      device: cases[0].device,
      browser: cases[0].browser,
      load: c => {
        set({
          caseId: c.id,
          device: structuredClone(c.device),
          browser: structuredClone(c.browser),
        });
        useHostMediaStore.setState({
          camera: c.shared.camera ? fakeCamera() : null,
          cameraError: c.shared.cameraError,
          microphone: c.shared.microphone ? sound() : null,
          microphoneError: c.shared.microphoneError,
          cameraStarting: c.shared.cameraStarting,
          microphoneStarting: c.shared.microphoneStarting,
        });
      },
      setDevice: change => set(s => ({ device: { ...s.device, ...change } })),
      setUsb: change =>
        set(s => ({ device: { ...s.device, usb: { ...s.device.usb, ...change } } })),
      setBrowser: change => set(s => ({ browser: { ...s.browser, ...change } })),
    }),
    { name: "jetkvm-media-lab", storage: createJSONStorage(() => sessionStorage) },
  ),
);

function mockDevice() {
  const lab = useLab.getState;
  const methods: Record<string, (params: never) => unknown> = {
    getUsbDevices: () => lab().device.usb,
    setUsbDevices: ({ devices }: { devices: UsbDeviceSet }) => {
      const gadget = gadgetOf(devices, lab().device.osServices);
      if (planEndpoints(gadget) === null) {
        throw new Error("the USB controller cannot operate this combination of USB devices");
      }
      lab().setUsb(gadget.usb);
      lab().setDevice({
        osServices: gadget.osServices,
        sound: lab().device.sound && gadget.usb.audio,
        cameraFault: lab().device.cameraFault && !gadget.usb.camera,
      });
      return null;
    },
    checkUsbDevices: ({ devices, keep }: { devices: UsbDeviceSet; keep?: string[] }) =>
      checkUsbDevices(gadgetOf(devices, lab().device.osServices), keep ?? []),
    getAudioConfig: () => ({ enabled: soundOn(lab().device) }),
    setAudioConfig: ({ params }: { params: { enabled: boolean } }) => {
      lab().setDevice({ sound: params.enabled && lab().device.usb.audio });
      return null;
    },
    getCameraState: () => cameraState(lab().device),
    getMicrophoneState: () => microphoneState(lab().device),
    getTLSState: () => {
      const { https } = lab().device;
      if (https) lab().setBrowser({ secure: true });
      return { mode: https ? "self-signed" : "" };
    },
    setTLSState: ({ state }: { state: { mode: string } }) => {
      const https = state.mode !== "disabled";
      lab().setDevice({ https });
      if (https) lab().setBrowser({ secure: true });
      return null;
    },
  };
  const channel = new EventTarget();
  return Object.assign(channel, {
    readyState: "open",
    send(data: string) {
      const request = JSON.parse(data) as { id: number; method: string; params: never };
      const method = methods[request.method];
      let reply: object;
      try {
        reply = method
          ? { result: method(request.params) }
          : { error: { code: -32601, message: "Method not found" } };
      } catch (err) {
        reply = {
          error: { code: -32603, message: "Internal error", data: (err as Error).message },
        };
      }
      setTimeout(() => {
        channel.dispatchEvent(
          new MessageEvent("message", {
            data: JSON.stringify({ jsonrpc: "2.0", id: request.id, ...reply }),
          }),
        );
      }, 80);
    },
  }) as unknown as RTCDataChannel;
}

const refused = () => shareError(new DOMException("Permission denied", "NotAllowedError"));

function mockBrowser(secure: boolean, session: boolean) {
  Object.defineProperty(navigator, "mediaDevices", {
    configurable: true,
    value: Object.assign(new EventTarget(), {
      getUserMedia: secure ? async () => new MediaStream() : undefined,
      enumerateDevices: async () => [...cameras, ...microphones],
    }),
  });

  const set = useHostMediaStore.setState;
  const browser = () => useLab.getState().browser;
  set({
    audioSender: session ? ({} as RTCRtpSender) : null,
    cameraDeviceId: cameras[0].deviceId,
    microphoneDeviceId: microphones[0].deviceId,
    startCamera: async (_pc, deviceId) =>
      set(
        browser().blockCamera
          ? { camera: null, cameraError: refused() }
          : {
              camera: fakeCamera(),
              cameraDeviceId: deviceId ?? cameras[0].deviceId,
              cameraError: null,
            },
      ),
    stopCamera: () => set({ camera: null }),
    startMicrophone: async deviceId =>
      set(
        browser().blockMicrophone
          ? { microphone: null, microphoneError: refused() }
          : {
              microphone: sound(),
              microphoneDeviceId: deviceId ?? microphones[0].deviceId,
              microphoneError: null,
            },
      ),
    stopMicrophone: () => set({ microphone: null }),
  });
  useRTCStore.setState({
    rpcDataChannel: useRTCStore.getState().rpcDataChannel ?? mockDevice(),
    mediaStream: sound(),
    peerConnection: session ? ({} as RTCPeerConnection) : null,
  });
}

function ActionBarButton({ sound, sharing }: { sound: boolean; sharing: boolean }) {
  return (
    <div>
      <Button
        size="XS"
        theme="light"
        text={m.action_bar_host_media()}
        data-testid="action-bar-host-media"
        LeadingIcon={({ className }) => (
          <HostMediaIcon className={className} sound={sound} sharing={sharing} />
        )}
      />
    </div>
  );
}

function StaticCase({ c }: { c: Case }) {
  return (
    <div className="w-[420px] space-y-2" data-testid={`case-${c.id}`}>
      <Link to={link({ case: c.id })} className="block font-semibold hover:underline">
        {c.name}
      </Link>
      <ActionBarButton sound={soundOn(c.device)} sharing={c.shared.camera || c.shared.microphone} />
      <HostMediaView {...staticProps(c)} />
    </div>
  );
}

function Check({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label className="flex cursor-pointer items-center gap-x-2 py-0.5">
      <input type="checkbox" checked={checked} onChange={e => onChange(e.target.checked)} />
      {label}
    </label>
  );
}

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div>
      <div className="mb-1 text-xs font-semibold tracking-wide text-slate-500 uppercase dark:text-slate-400">
        {title}
      </div>
      {children}
    </div>
  );
}

const mice = { absolute_mouse: false, relative_mouse: false };

const usbNames: [keyof UsbDeviceConfig, string][] = [
  ["keyboard", "Keyboard"],
  ["absolute_mouse", "Absolute mouse"],
  ["relative_mouse", "Relative mouse"],
  ["mass_storage", "Mass storage"],
  ["serial_console", "Serial console"],
  ["audio", "Speaker"],
  ["microphone", "Microphone"],
  ["camera", "Camera"],
];

function Controls() {
  const { device, browser, setDevice, setUsb, setBrowser } = useLab();
  const used = planEndpoints({ usb: device.usb, osServices: device.osServices });
  const endpoints =
    used === null ? "no endpoint layout fits" : `${used} of ${IN_ENDPOINTS} IN endpoints`;
  return (
    <div className="w-[250px] shrink-0 space-y-4" data-testid="lab-controls">
      <Group title="Target computer">
        <Check
          label="An app has the camera open"
          checked={device.targetCamera}
          onChange={targetCamera => setDevice({ targetCamera })}
        />
        <Check
          label="An app records the microphone"
          checked={device.targetMicrophone}
          onChange={targetMicrophone => setDevice({ targetMicrophone })}
        />
        <Check
          label="Mutes the microphone"
          checked={device.targetMutes}
          onChange={targetMutes => setDevice({ targetMutes })}
        />
      </Group>
      <Group title={`JetKVM USB devices (${endpoints})`}>
        {usbNames.map(([key, label]) => (
          <Check
            key={key}
            label={label}
            checked={device.usb[key]}
            onChange={on => setUsb(on && key in mice ? { ...mice, [key]: true } : { [key]: on })}
          />
        ))}
        <Check
          label="OS Services"
          checked={device.osServices}
          onChange={osServices => setDevice({ osServices })}
        />
      </Group>
      <Group title="JetKVM settings">
        <Check
          label="Speaker sound"
          checked={device.sound}
          onChange={sound => setDevice({ sound })}
        />
        <Check
          label="HTTPS (self-signed)"
          checked={device.https}
          onChange={https => setDevice({ https })}
        />
        <Check
          label="USB camera did not connect"
          checked={device.cameraFault}
          onChange={cameraFault => setDevice({ cameraFault })}
        />
      </Group>
      <Group title="Browser">
        <Check
          label="Page opened over HTTPS"
          checked={browser.secure}
          onChange={secure => setBrowser({ secure })}
        />
        <Check
          label="Session connected"
          checked={browser.session}
          onChange={session => setBrowser({ session })}
        />
        <Check
          label="Blocks the camera permission"
          checked={browser.blockCamera}
          onChange={blockCamera => setBrowser({ blockCamera })}
        />
        <Check
          label="Blocks the microphone permission"
          checked={browser.blockMicrophone}
          onChange={blockMicrophone => setBrowser({ blockMicrophone })}
        />
      </Group>
    </div>
  );
}

function Sandbox() {
  const { device, browser } = useLab();
  const sharing = useHostMediaStore(s => !!s.camera || !!s.microphone);
  useMemo(() => mockBrowser(browser.secure, browser.session), [browser.secure, browser.session]);

  const speaker = `${device.usb.audio}-${device.sound}`;
  return (
    <div className="flex flex-wrap items-start gap-8" data-testid="lab-sandbox">
      <Controls />
      <div className="w-[420px] shrink-0 space-y-2">
        <ActionBarButton sound={soundOn(device)} sharing={sharing} />
        <HostMediaPopover key={`${browser.secure}-${browser.session}-${speaker}`} />
      </div>
      <div className="w-[600px]" key={`${JSON.stringify(device.usb)}-${device.osServices}`}>
        <UsbDeviceSetting />
      </div>
    </div>
  );
}

function link(params: Record<string, string>) {
  const next = new URLSearchParams(window.location.search);
  for (const [key, value] of Object.entries(params)) next.set(key, value);
  return `?${next}`;
}

export default function PlaygroundMediaRoute() {
  const [query] = useSearchParams();
  const selected = cases.find(c => c.id === query.get("case"));
  const dark = query.get("theme") !== "light";
  const { caseId, load } = useLab();

  useEffect(() => {
    document.documentElement.classList.toggle("dark", dark);
  }, [dark]);

  useEffect(() => {
    if (selected && selected.id !== caseId) load(selected);
  }, [selected, caseId, load]);

  const tab = "block rounded-sm px-2 py-1 hover:bg-blue-50 dark:hover:bg-slate-800";
  const current = "bg-blue-100 font-semibold dark:bg-slate-700";

  return (
    <div className="grid h-screen grid-cols-[250px_1fr] bg-slate-50 text-sm text-black dark:bg-slate-900 dark:text-white">
      <nav className="space-y-0.5 overflow-y-auto border-r border-slate-800/20 p-2 dark:border-slate-300/20">
        <Link to={link({ case: "all" })} className={cx(tab, !selected && current)}>
          All states
        </Link>
        <div className="px-2 pt-3 pb-1 text-xs font-semibold tracking-wide text-slate-500 uppercase dark:text-slate-400">
          Sandbox, start from
        </div>
        {cases.map(c => (
          <Link
            key={c.id}
            to={link({ case: c.id })}
            className={cx(tab, c.id === selected?.id && current)}
          >
            {c.name}
          </Link>
        ))}
        {selected && (
          <button className={cx(tab, "mt-3 w-full text-left")} onClick={() => load(selected)}>
            Reset this state
          </button>
        )}
        <Link to={link({ theme: dark ? "light" : "dark" })} className={cx(tab, "mt-3")}>
          {dark ? "Light theme" : "Dark theme"}
        </Link>
      </nav>

      <main className="overflow-y-auto p-4">
        {selected ? (
          selected.id === caseId && <Sandbox key={selected.id} />
        ) : (
          <div className="flex flex-wrap items-start gap-x-6 gap-y-8">
            {cases.map(c => (
              <StaticCase key={c.id} c={c} />
            ))}
          </div>
        )}
      </main>
    </div>
  );
}
