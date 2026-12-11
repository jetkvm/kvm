import { create } from "zustand";

export const CAMERA_CHANNEL_LABEL = "camera";
const CAMERA_SOCKET_PATH = "/webrtc/camera";
const DIRECT_TO_DEVICE = import.meta.env.MODE === "device";
const CHUNK_LAST = 0x01;
const ACK_SIZE = 6;
const QUALITY_MIN = 0.3;
const QUALITY_MAX = 0.9;
const QUALITY_START = 0.6;
const BUDGET_SHARE = 0.85;
const DELIVERY_SHARE = 0.7;
const RATE_MIN = 50;
const RATE_RISE = 1.05;
const RATE_FALL = 0.8;
const LAG_LOW_MS = 6;
const LAG_HIGH_MS = 20;
const LAG_SEVERE_MS = 60;
const PROBE_CHUNKS = 4;
const SLICE_MS = 4;
const FPS_MIN = 5;
const BYTES_PER_PIXEL = 0.03;
const RETRY_MS = 50;
const SOCKET_RETRY_MIN_MS = 1000;
const SOCKET_RETRY_MAX_MS = 30000;
const FPS_SMOOTHING = 0.2;

export interface CameraLink {
  name: "channel" | "socket";
  chunk: number;
  rateStart: number;
  rateMax: number;
}

export const CHANNEL_LINK: CameraLink = {
  name: "channel",
  chunk: 1100,
  rateStart: 300,
  rateMax: 600,
};
export const SOCKET_LINK: CameraLink = {
  name: "socket",
  chunk: 4096,
  rateStart: 600,
  rateMax: 1200,
};

export interface HostCameraStream {
  socket?: string;
  streaming: boolean;
  width: number;
  height: number;
  fps: number;
  maxSize: number;
  budget: number;
}

export interface CameraSendStats {
  frames: number;
  fps: number;
  skipped: number;
  lastBytes: number;
  quality: number;
  target: number;
  encodeMs: number;
  deliveryMs: number;
  latencyMs: number;
  lagMs: number;
  rate: number;
  intervalMs: number;
  link: CameraLink["name"];
}

const idleStream: HostCameraStream = {
  streaming: false,
  width: 0,
  height: 0,
  fps: 0,
  maxSize: 0,
  budget: 0,
};

export function mediaDevicesAvailable() {
  return typeof navigator !== "undefined" && !!navigator.mediaDevices?.getUserMedia;
}

export function nextQuality(quality: number, bytes: number, target: number) {
  if (bytes > target) {
    return Math.max(QUALITY_MIN, quality * Math.sqrt(target / bytes) - 0.02);
  }
  if (bytes < target * 0.3) {
    return Math.min(QUALITY_MAX, quality + 0.1);
  }
  if (bytes < target * 0.6) {
    return Math.min(QUALITY_MAX, quality + 0.02);
  }
  return quality;
}

export function nextRate(
  rate: number,
  slow: number,
  bytes: number,
  lagMs: number,
  link: CameraLink,
) {
  if (lagMs > LAG_HIGH_MS) {
    if (slow === 0 && lagMs <= LAG_SEVERE_MS) return { rate, slow: 1 };
    return { rate: Math.max(RATE_MIN, rate * RATE_FALL), slow: 0 };
  }
  if (lagMs < LAG_LOW_MS && bytes >= PROBE_CHUNKS * link.chunk) {
    return { rate: Math.min(link.rateMax, rate * RATE_RISE), slow: 0 };
  }
  return { rate, slow: 0 };
}

export function chunksDue(
  elapsedMs: number,
  rate: number,
  sent: number,
  total: number,
  chunk: number,
) {
  const due = Math.floor((elapsedMs * rate) / chunk) + 1;
  const burst = Math.max(2, Math.ceil((2 * SLICE_MS * rate) / chunk));
  return Math.min(total, due, sent + burst);
}

export function wantedBytes(stream: HostCameraStream, quality: number, lastBytes: number) {
  const wanted = stream.width * stream.height * BYTES_PER_PIXEL;
  return quality >= QUALITY_MAX && lastBytes > 0 ? Math.min(wanted, lastBytes) : wanted;
}

export function framePlan(rate: number, stream: HostCameraStream, wanted: number) {
  const usable = rate * DELIVERY_SHARE;
  const intervalMs = Math.min(1000 / FPS_MIN, Math.max(1000 / stream.fps, wanted / usable));
  return { intervalMs, target: Math.min(stream.budget * BUDGET_SHARE, usable * intervalMs) };
}

export function frameSlot(now: number, planned: number, intervalMs: number) {
  return planned > 0 && now - planned < intervalMs ? planned : now;
}

export function coverCrop(srcWidth: number, srcHeight: number, width: number, height: number) {
  const scale = Math.max(width / srcWidth, height / srcHeight);
  const sw = width / scale;
  const sh = height / scale;
  return { sx: (srcWidth - sw) / 2, sy: (srcHeight - sh) / 2, sw, sh };
}

export function chunkFrame(frame: Uint8Array, size: number): Uint8Array<ArrayBuffer>[] {
  const payload = size - 1;
  const chunks: Uint8Array<ArrayBuffer>[] = [];
  for (let offset = 0; offset < frame.length || chunks.length === 0; offset += payload) {
    const part = frame.subarray(offset, offset + payload);
    const chunk = new Uint8Array(part.length + 1);
    chunk[0] = offset + payload >= frame.length ? CHUNK_LAST : 0;
    chunk.set(part, 1);
    chunks.push(chunk);
  }
  return chunks;
}

type Canvas = OffscreenCanvas | HTMLCanvasElement;

function makeCanvas(width: number, height: number): Canvas {
  if (typeof OffscreenCanvas !== "undefined") return new OffscreenCanvas(width, height);
  const c = document.createElement("canvas");
  c.width = width;
  c.height = height;
  return c;
}

function encodeJpeg(canvas: Canvas, quality: number): Promise<Blob> {
  if ("convertToBlob" in canvas) return canvas.convertToBlob({ type: "image/jpeg", quality });
  return new Promise((resolve, reject) =>
    canvas.toBlob(
      b => (b ? resolve(b) : reject(new Error("JPEG encode failed"))),
      "image/jpeg",
      quality,
    ),
  );
}

interface EncodedFrame {
  jpeg: Uint8Array;
  stream: HostCameraStream;
  capturedAt: number;
}

interface Wire {
  link: CameraLink;
  frames: number;
  send: (chunk: Uint8Array<ArrayBuffer>) => void;
  open: () => boolean;
}

interface FrameInFlight {
  wire: Wire;
  frame: number;
  capturedAt: number;
  slot: number;
  at: number;
  lastAt: number;
  bytes: number;
}

class CameraSender {
  private video = document.createElement("video");
  private canvas: Canvas | null = null;
  private context: OffscreenCanvasRenderingContext2D | CanvasRenderingContext2D | null = null;
  private encodeTimer: ReturnType<typeof setTimeout> | null = null;
  private transmitTimer: ReturnType<typeof setTimeout> | null = null;
  private encoding = false;
  private stopped = false;
  private stream: HostCameraStream = idleStream;
  private ready: EncodedFrame | null = null;
  private inFlight: FrameInFlight | null = null;
  private notBefore = 0;
  private lastSentAt = 0;
  private slow = 0;
  stats: CameraSendStats = {
    frames: 0,
    fps: 0,
    skipped: 0,
    lastBytes: 0,
    quality: QUALITY_START,
    target: 0,
    encodeMs: 0,
    deliveryMs: 0,
    latencyMs: 0,
    lagMs: 0,
    rate: CHANNEL_LINK.rateStart,
    intervalMs: 0,
    link: CHANNEL_LINK.name,
  };

  private channel: RTCDataChannel;
  private channelWire: Wire;
  private socketToken = "";
  private socket: WebSocket | null = null;
  private socketWire: Wire | null = null;
  private socketTimer: ReturnType<typeof setTimeout> | null = null;
  private socketFailures = 0;
  private wire: Wire;
  readonly media: MediaStream;
  private onStream: (stream: HostCameraStream) => void;

  constructor(
    channel: RTCDataChannel,
    media: MediaStream,
    onStream: (stream: HostCameraStream) => void,
  ) {
    this.channel = channel;
    this.channelWire = {
      link: CHANNEL_LINK,
      frames: 0,
      send: chunk => channel.send(chunk),
      open: () => channel.readyState === "open",
    };
    this.wire = this.channelWire;
    this.media = media;
    this.onStream = onStream;
    this.video.muted = true;
    this.video.playsInline = true;
    this.video.srcObject = media;
    void this.video.play();
    channel.binaryType = "arraybuffer";
    channel.onmessage = e => {
      if (typeof e.data === "string") {
        const stream = { ...idleStream, ...(JSON.parse(e.data) as Partial<HostCameraStream>) };
        if (stream.socket && DIRECT_TO_DEVICE && !this.socketToken) {
          this.socketToken = stream.socket;
          this.openSocket();
        }
        this.setStream(stream);
        return;
      }
      this.acknowledged(this.channelWire, e.data as ArrayBuffer);
    };
    channel.onclose = () => {
      this.socket?.close();
      this.setStream(idleStream);
    };
  }

  private openSocket() {
    const scheme = window.location.protocol === "https:" ? "wss:" : "ws:";
    const socket = new WebSocket(`${scheme}//${window.location.host}${CAMERA_SOCKET_PATH}`);
    const wire: Wire = {
      link: SOCKET_LINK,
      frames: 0,
      send: chunk => socket.send(chunk),
      open: () => socket.readyState === WebSocket.OPEN,
    };
    socket.binaryType = "arraybuffer";
    socket.onopen = () => {
      socket.send(this.socketToken);
      this.socketWire = wire;
    };
    socket.onmessage = e => {
      if (typeof e.data === "string") return;
      this.socketFailures = 0;
      this.acknowledged(wire, e.data as ArrayBuffer);
    };
    socket.onclose = () => {
      this.socket = null;
      if (this.socketWire === wire) this.socketWire = null;
      if (this.inFlight?.wire === wire) {
        this.inFlight = null;
        this.transmitWhenClear();
      }
      if (this.stopped || this.channel.readyState !== "open") return;
      const delay = Math.min(SOCKET_RETRY_MAX_MS, SOCKET_RETRY_MIN_MS * 2 ** this.socketFailures++);
      this.socketTimer = setTimeout(() => this.openSocket(), delay);
    };
    this.socket = socket;
  }

  private acknowledged(wire: Wire, data: ArrayBuffer) {
    if (data.byteLength !== ACK_SIZE) return;
    const ack = new DataView(data);
    this.delivered(wire, ack.getUint32(0, true), ack.getUint16(4, true));
  }

  private nextWire() {
    const wire = this.socketWire?.open() ? this.socketWire : this.channelWire;
    if (wire !== this.wire) {
      this.wire = wire;
      this.slow = 0;
      this.stats.rate = wire.link.rateStart;
      this.stats.link = wire.link.name;
      this.plan();
    }
    return wire;
  }

  private setStream(stream: HostCameraStream) {
    this.stream = stream;
    this.ready = null;
    this.onStream(stream);
    if (!stream.streaming || this.stopped) return;
    if (
      !this.canvas ||
      this.canvas.width !== stream.width ||
      this.canvas.height !== stream.height
    ) {
      this.canvas = makeCanvas(stream.width, stream.height);
      this.context = this.canvas.getContext("2d", { alpha: false }) as
        | OffscreenCanvasRenderingContext2D
        | CanvasRenderingContext2D;
    }
    this.plan();
    this.encodeAt(performance.now());
  }

  private plan() {
    const wanted = wantedBytes(this.stream, this.stats.quality, this.stats.lastBytes);
    const plan = framePlan(this.stats.rate, this.stream, wanted);
    this.stats.target = plan.target;
    this.stats.intervalMs = plan.intervalMs;
  }

  private encodeAt(at: number) {
    if (this.encodeTimer) clearTimeout(this.encodeTimer);
    this.encodeTimer = setTimeout(() => void this.encode(), Math.max(0, at - performance.now()));
  }

  private async encode() {
    const { stream } = this;
    if (!stream.streaming || this.stopped || this.encoding || this.ready) return;
    if (this.video.readyState < HTMLMediaElement.HAVE_CURRENT_DATA) {
      this.encodeAt(performance.now() + RETRY_MS);
      return;
    }
    this.encoding = true;
    try {
      const capturedAt = performance.now();
      const canvas = this.canvas!;
      const crop = coverCrop(
        this.video.videoWidth,
        this.video.videoHeight,
        canvas.width,
        canvas.height,
      );
      this.context!.drawImage(
        this.video,
        crop.sx,
        crop.sy,
        crop.sw,
        crop.sh,
        0,
        0,
        canvas.width,
        canvas.height,
      );
      const blob = await encodeJpeg(canvas, this.stats.quality);
      const jpeg = new Uint8Array(await blob.arrayBuffer());
      if (this.stopped || this.stream !== stream) return;
      const reducible = this.stats.quality > QUALITY_MIN;
      this.stats.encodeMs = performance.now() - capturedAt;
      this.stats.lastBytes = jpeg.length;
      this.stats.quality = nextQuality(this.stats.quality, jpeg.length, this.stats.target);
      if (jpeg.length > stream.maxSize || (reducible && jpeg.length > this.stats.target * 2)) {
        this.stats.skipped++;
        return;
      }
      this.ready = { jpeg, stream, capturedAt };
    } catch (err) {
      console.error("camera frame failed", err);
    } finally {
      this.encoding = false;
      if (this.ready) this.transmitWhenClear();
      else if (!this.stopped) this.encodeAt(performance.now() + RETRY_MS);
    }
  }

  private transmitWhenClear() {
    const { ready } = this;
    if (!ready || this.inFlight || this.stopped) return;
    if (ready.stream !== this.stream || !this.nextWire().open()) {
      this.ready = null;
      this.encodeAt(performance.now() + RETRY_MS);
      return;
    }
    const wait = this.notBefore - performance.now();
    if (wait > 0) {
      if (this.transmitTimer) clearTimeout(this.transmitTimer);
      this.transmitTimer = setTimeout(() => this.transmitWhenClear(), wait);
      return;
    }
    this.ready = null;
    void this.transmit(ready);
  }

  private async transmit(ready: EncodedFrame) {
    const wire = this.nextWire();
    const chunks = chunkFrame(ready.jpeg, wire.link.chunk);
    const at = performance.now();
    const slot = frameSlot(at, this.notBefore, this.stats.intervalMs);
    const flight: FrameInFlight = {
      wire,
      frame: ++wire.frames,
      capturedAt: ready.capturedAt,
      slot,
      at,
      lastAt: at,
      bytes: ready.jpeg.length,
    };
    this.inFlight = flight;
    this.stats.frames++;
    if (this.lastSentAt > 0) {
      this.stats.fps += (1000 / Math.max(1, at - this.lastSentAt) - this.stats.fps) * FPS_SMOOTHING;
    }
    this.lastSentAt = at;
    this.encodeAt(slot + this.stats.intervalMs - this.stats.encodeMs);
    try {
      for (let next = 0; next < chunks.length; ) {
        const due = chunksDue(
          performance.now() - at,
          this.stats.rate,
          next,
          chunks.length,
          wire.link.chunk,
        );
        while (next < due) wire.send(chunks[next++]);
        flight.lastAt = performance.now();
        if (next < chunks.length) await new Promise(resolve => setTimeout(resolve, SLICE_MS));
        if (this.stopped || !wire.open()) return;
      }
    } catch (err) {
      console.error("camera frame send failed", err);
    }
  }

  private delivered(wire: Wire, frame: number, arrivalMs: number) {
    const sent = this.inFlight;
    if (!sent || sent.wire !== wire || sent.frame !== frame) return;
    this.inFlight = null;
    const now = performance.now();
    this.stats.deliveryMs = now - sent.at;
    this.stats.latencyMs = now - sent.capturedAt;
    this.stats.lagMs = arrivalMs - (sent.lastAt - sent.at);
    const next = nextRate(this.stats.rate, this.slow, sent.bytes, this.stats.lagMs, wire.link);
    this.stats.rate = next.rate;
    this.slow = next.slow;
    if (!this.stream.streaming) return;
    this.plan();
    this.notBefore = Math.max(
      sent.slot + this.stats.intervalMs,
      sent.at + (sent.lastAt - sent.at) / DELIVERY_SHARE,
    );
    this.transmitWhenClear();
  }

  stop() {
    this.stopped = true;
    if (this.encodeTimer) clearTimeout(this.encodeTimer);
    if (this.transmitTimer) clearTimeout(this.transmitTimer);
    if (this.socketTimer) clearTimeout(this.socketTimer);
    this.media.getTracks().forEach(t => t.stop());
    this.video.srcObject = null;
    this.socket?.close();
    if (this.channel.readyState === "open" || this.channel.readyState === "connecting") {
      this.channel.close();
    }
  }
}

interface HostMediaState {
  audioSender: RTCRtpSender | null;
  setAudioSender: (sender: RTCRtpSender | null) => void;
  speakerSound: boolean | null;
  setSpeakerSound: (enabled: boolean | null) => void;
  shareDevices: boolean;
  setShareDevices: (on: boolean) => void;

  camera: CameraSender | null;
  cameraDeviceId: string | null;
  cameraStream: HostCameraStream;
  cameraError: ShareError | null;
  cameraStarting: boolean;
  startCamera: (pc: RTCPeerConnection, deviceId?: string) => Promise<void>;
  stopCamera: () => void;

  microphone: MediaStream | null;
  microphoneDeviceId: string | null;
  microphoneError: ShareError | null;
  microphoneStarting: boolean;
  startMicrophone: (deviceId?: string) => Promise<void>;
  stopMicrophone: () => void;

  stopAll: () => void;
}

export type ShareError = "blocked" | "not-found" | "busy" | "failed";

const shareErrors: Record<string, ShareError> = {
  NotAllowedError: "blocked",
  SecurityError: "blocked",
  NotFoundError: "not-found",
  OverconstrainedError: "not-found",
  NotReadableError: "busy",
  AbortError: "busy",
};

export function shareError(err: unknown): ShareError {
  console.error("Share failed", err);
  return (err instanceof Error && shareErrors[err.name]) || "failed";
}

let cameraRequest = 0;
let microphoneRequest = 0;

export const useHostMediaStore = create<HostMediaState>((set, get) => ({
  audioSender: null,
  setAudioSender: sender => set({ audioSender: sender }),
  speakerSound: null,
  setSpeakerSound: enabled => set({ speakerSound: enabled }),
  shareDevices: false,
  setShareDevices: on => set({ shareDevices: on }),

  camera: null,
  cameraDeviceId: null,
  cameraStream: idleStream,
  cameraError: null,
  cameraStarting: false,
  startCamera: async (pc, deviceId) => {
    get().stopCamera();
    const request = cameraRequest;
    set({ cameraStarting: true });
    let media: MediaStream | undefined;
    try {
      media = await navigator.mediaDevices.getUserMedia({
        video: {
          deviceId: deviceId ? { exact: deviceId } : undefined,
          width: { ideal: 1280 },
          height: { ideal: 720 },
          frameRate: { ideal: 30 },
        },
      });
      if (request !== cameraRequest) {
        media.getTracks().forEach(t => t.stop());
        return;
      }
      const channel = pc.createDataChannel(CAMERA_CHANNEL_LABEL, {
        ordered: true,
      });
      const camera = new CameraSender(channel, media, stream => {
        if (get().camera === camera) set({ cameraStream: stream });
      });
      const track = media.getVideoTracks()[0];
      track.addEventListener("ended", () => {
        if (get().camera === camera) get().stopCamera();
      });
      set({
        camera,
        cameraDeviceId: track.getSettings().deviceId ?? deviceId ?? null,
        cameraError: null,
        cameraStarting: false,
      });
    } catch (err) {
      media?.getTracks().forEach(t => t.stop());
      const error = shareError(err);
      if (request === cameraRequest) set({ cameraError: error, cameraStarting: false });
    }
  },
  stopCamera: () => {
    cameraRequest++;
    get().camera?.stop();
    set({ camera: null, cameraStream: idleStream, cameraStarting: false });
  },

  microphone: null,
  microphoneDeviceId: null,
  microphoneError: null,
  microphoneStarting: false,
  startMicrophone: async deviceId => {
    const sender = get().audioSender;
    if (!sender) {
      set({ microphoneError: "failed" });
      return;
    }
    const request = ++microphoneRequest;
    set({ microphoneStarting: true });
    let media: MediaStream | undefined;
    try {
      media = await navigator.mediaDevices.getUserMedia({
        audio: {
          deviceId: deviceId ? { exact: deviceId } : undefined,
          channelCount: 1,
          echoCancellation: true,
          noiseSuppression: true,
          autoGainControl: true,
        },
      });
      const track = media.getAudioTracks()[0];
      if (request === microphoneRequest) await sender.replaceTrack(track);
      if (request !== microphoneRequest) {
        media.getTracks().forEach(t => t.stop());
        return;
      }
      get()
        .microphone?.getTracks()
        .forEach(t => t.stop());
      track.addEventListener("ended", () => {
        if (get().microphone === media) get().stopMicrophone();
      });
      set({
        microphone: media,
        microphoneDeviceId: track.getSettings().deviceId ?? deviceId ?? null,
        microphoneError: null,
        microphoneStarting: false,
      });
    } catch (err) {
      media?.getTracks().forEach(t => t.stop());
      const error = shareError(err);
      if (request === microphoneRequest) {
        set({ microphoneError: error, microphoneStarting: false });
      }
    }
  },
  stopMicrophone: () => {
    microphoneRequest++;
    void get().audioSender?.replaceTrack(null);
    get()
      .microphone?.getTracks()
      .forEach(t => t.stop());
    set({ microphone: null, microphoneStarting: false });
  },

  stopAll: () => {
    get().stopCamera();
    get().stopMicrophone();
  },
}));
