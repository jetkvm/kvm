import { m } from "@localizations/messages.js";

export const POLL_MS = 1000;
export const HISTORY_MS = 120_000;
export const VERDICT_WINDOW_MS = 10_000;
const GAP_MS = 3 * POLL_MS;
const MIN_VERDICT_POINTS = 5;

export const RTT_LIMIT_MS = 150;
export const LOSS_LIMIT_PERCENT = 1;
export const JITTER_LIMIT_MS = 30;
export const DROPPED_LIMIT_PERCENT = 10;

export interface RawSample {
  at: number;
  clock: number;
  rtt: number | null;
  relayed: boolean;
  remoteAddress: string | null;
  pathId: string | null;
  pathBytesReceived: number;
  pathBytesSent: number;
  hasVideo: boolean;
  codec: string | null;
  width: number | null;
  height: number | null;
  jitter: number | null;
  bytesReceived: number;
  packetsReceived: number;
  packetsLost: number;
  framesDecoded: number;
  framesDropped: number;
  jitterBufferDelay: number | null;
  jitterBufferEmittedCount: number | null;
}

export interface Point {
  at: number;
  rttMs: number | null;
  jitterMs: number | null;
  playbackDelayMs: number | null;
  lossPercent: number | null;
  fps: number | null;
  kbps: number | null;
  bytes: number;
  received: number;
  lost: number;
  decoded: number;
  dropped: number;
}

interface Report {
  type: string;
  [key: string]: unknown;
}

interface Reports {
  forEach(callback: (report: Report) => void): void;
  get(id: string): Report | undefined;
}

const numberOr = <T>(value: unknown, fallback: T) =>
  typeof value === "number" && Number.isFinite(value) ? value : fallback;

const textOr = (value: unknown, fallback: string) => (typeof value === "string" ? value : fallback);

const codecNames: Record<string, string> = { "video/h264": "H.264", "video/h265": "H.265" };

export function readSample(reports: Reports, at: number): RawSample {
  let video: Report | undefined;
  let selectedPairId: string | undefined;
  let selectedPair: Report | undefined;
  let nominatedPair: Report | undefined;
  reports.forEach(report => {
    if (report.type === "inbound-rtp" && report.kind === "video") video = report;
    if (report.type === "transport" && typeof report.selectedCandidatePairId === "string") {
      selectedPairId = report.selectedCandidatePairId;
    }
    if (report.type === "candidate-pair" && report.selected === true) selectedPair = report;
    if (
      report.type === "candidate-pair" &&
      report.nominated === true &&
      report.state === "succeeded"
    ) {
      nominatedPair = report;
    }
  });

  const pair =
    (selectedPairId ? reports.get(selectedPairId) : undefined) ?? selectedPair ?? nominatedPair;
  const local = reports.get(textOr(pair?.localCandidateId, ""));
  const remote = reports.get(textOr(pair?.remoteCandidateId, ""));
  const mimeType = textOr(reports.get(textOr(video?.codecId, ""))?.mimeType, "");

  return {
    at,
    clock: numberOr(video?.timestamp ?? pair?.timestamp, at),
    rtt: numberOr(pair?.currentRoundTripTime, null),
    relayed: local?.candidateType === "relay" || remote?.candidateType === "relay",
    remoteAddress: textOr(remote?.address, "") || null,
    pathId: textOr(pair?.id, "") || null,
    pathBytesReceived: numberOr(pair?.bytesReceived, 0),
    pathBytesSent: numberOr(pair?.bytesSent, 0),
    hasVideo: video !== undefined,
    codec: codecNames[mimeType.toLowerCase()] ?? (mimeType.replace(/^video\//, "") || null),
    width: numberOr(video?.frameWidth, null),
    height: numberOr(video?.frameHeight, null),
    jitter: numberOr(video?.jitter, null),
    bytesReceived: numberOr(video?.bytesReceived, 0),
    packetsReceived: numberOr(video?.packetsReceived, 0),
    packetsLost: numberOr(video?.packetsLost, 0),
    framesDecoded: numberOr(video?.framesDecoded, 0),
    framesDropped: numberOr(video?.framesDropped, 0),
    jitterBufferDelay: numberOr(video?.jitterBufferDelay, null),
    jitterBufferEmittedCount: numberOr(video?.jitterBufferEmittedCount, null),
  };
}

function playbackDelayMs(previous: RawSample, current: RawSample) {
  if (
    previous.jitterBufferDelay === null ||
    current.jitterBufferDelay === null ||
    previous.jitterBufferEmittedCount === null ||
    current.jitterBufferEmittedCount === null
  ) {
    return null;
  }
  const delay = current.jitterBufferDelay - previous.jitterBufferDelay;
  const emitted = current.jitterBufferEmittedCount - previous.jitterBufferEmittedCount;
  return delay >= 0 && emitted > 0 ? (delay / emitted) * 1000 : null;
}

export function toPoint(previous: RawSample, current: RawSample): Point | null {
  const seconds = (current.clock - previous.clock) / 1000;
  const bytes = current.bytesReceived - previous.bytesReceived;
  const received = current.packetsReceived - previous.packetsReceived;
  const decoded = current.framesDecoded - previous.framesDecoded;
  const dropped = current.framesDropped - previous.framesDropped;
  if (
    seconds <= 0 ||
    seconds * 1000 > GAP_MS ||
    bytes < 0 ||
    received < 0 ||
    decoded < 0 ||
    dropped < 0
  )
    return null;

  const lost = Math.max(0, current.packetsLost - previous.packetsLost);
  const packets = received + lost;
  const video = current.hasVideo && previous.hasVideo;
  return {
    at: current.at,
    rttMs: current.rtt === null ? null : current.rtt * 1000,
    jitterMs: current.jitter === null ? null : current.jitter * 1000,
    playbackDelayMs: playbackDelayMs(previous, current),
    lossPercent: !video ? null : packets > 0 ? (lost / packets) * 100 : 0,
    fps: video ? decoded / seconds : null,
    kbps: video ? (bytes * 8) / 1000 / seconds : null,
    bytes,
    received,
    lost,
    decoded,
    dropped,
  };
}

export type PathBaselines = Map<string, { received: number; sent: number }>;

export function pathUsage(baselines: PathBaselines, sample: RawSample) {
  if (sample.pathId === null) return { bytesReceived: 0, bytesSent: 0 };
  const baseline = baselines.get(sample.pathId) ?? { received: 0, sent: 0 };
  baselines.set(sample.pathId, {
    received: sample.pathBytesReceived,
    sent: sample.pathBytesSent,
  });
  return {
    bytesReceived: Math.max(0, sample.pathBytesReceived - baseline.received),
    bytesSent: Math.max(0, sample.pathBytesSent - baseline.sent),
  };
}

export function appendPoint(points: Point[], point: Point) {
  return [...points.filter(existing => point.at - existing.at <= HISTORY_MS), point];
}

export type Metric = "rttMs" | "jitterMs" | "playbackDelayMs" | "lossPercent" | "fps" | "kbps";

export interface ChartPoint {
  at: number;
  value: number | null;
}

export function series(points: Point[], metric: Metric): ChartPoint[] {
  const result: ChartPoint[] = [];
  let previousAt: number | null = null;
  for (const point of points) {
    const value = point[metric];
    if (value === null) continue;
    if (previousAt !== null && point.at - previousAt > GAP_MS) {
      result.push({ at: (previousAt + point.at) / 2, value: null });
    }
    result.push({ at: point.at, value });
    previousAt = point.at;
  }
  return result;
}

export type Verdict =
  | { status: "waiting" }
  | { status: "good" }
  | { status: "problem"; question: number; title: string; summary: string; steps: string[] };

export const questionNames = () => [
  m.connection_quality_check_round_trip(),
  m.connection_quality_check_packet_loss(),
  m.connection_quality_check_steady_delivery(),
  m.connection_quality_check_browser_playback(),
];

function median(values: number[]) {
  const sorted = [...values].sort((a, b) => a - b);
  const middle = Math.floor(sorted.length / 2);
  return sorted.length % 2 === 1 ? sorted[middle] : (sorted[middle - 1] + sorted[middle]) / 2;
}

const medianOf = (points: Point[], metric: "rttMs" | "jitterMs") => {
  const values = points.map(point => point[metric]).filter(value => value !== null);
  return values.length > 0 ? median(values) : 0;
};

const sum = (points: Point[], key: "received" | "lost" | "decoded" | "dropped") =>
  points.reduce((total, point) => total + point[key], 0);

const percent = (part: number, whole: number) => (whole > 0 ? (part / whole) * 100 : 0);

const oneDecimal = (value: number) => String(Math.round(value * 10) / 10);

export function measure(points: Point[]) {
  const latest = points.at(-1);
  const recent = latest ? points.filter(point => latest.at - point.at <= VERDICT_WINDOW_MS) : [];
  const lost = sum(recent, "lost");
  const dropped = sum(recent, "dropped");
  return {
    ready: recent.length >= MIN_VERDICT_POINTS,
    rtt: medianOf(recent, "rttMs"),
    loss: percent(lost, lost + sum(recent, "received")),
    jitter: medianOf(recent, "jitterMs"),
    dropped: percent(dropped, dropped + sum(recent, "decoded")),
  };
}

export function assess(points: Point[], relayed: boolean): Verdict {
  const { ready, rtt, loss, jitter, dropped } = measure(points);
  if (!ready) return { status: "waiting" };

  if (rtt > RTT_LIMIT_MS) {
    const ms = String(Math.round(rtt));
    return {
      status: "problem",
      question: 1,
      title: m.connection_quality_slow_title(),
      summary: relayed
        ? m.connection_quality_slow_relayed_summary({ ms })
        : m.connection_quality_slow_summary({ ms }),
      steps: relayed
        ? [m.connection_quality_step_direct_path(), m.connection_quality_step_traffic()]
        : [m.connection_quality_step_cable(), m.connection_quality_step_traffic()],
    };
  }

  if (loss > LOSS_LIMIT_PERCENT) {
    return {
      status: "problem",
      question: 2,
      title: m.connection_quality_loss_title(),
      summary: m.connection_quality_loss_summary({ percent: oneDecimal(loss) }),
      steps: [
        m.connection_quality_step_cable(),
        m.connection_quality_step_traffic(),
        m.connection_quality_step_lower_quality(),
      ],
    };
  }

  if (jitter > JITTER_LIMIT_MS) {
    return {
      status: "problem",
      question: 3,
      title: m.connection_quality_uneven_title(),
      summary: m.connection_quality_uneven_summary({ ms: String(Math.round(jitter)) }),
      steps: [m.connection_quality_step_cable(), m.connection_quality_step_traffic()],
    };
  }

  if (dropped > DROPPED_LIMIT_PERCENT) {
    return {
      status: "problem",
      question: 4,
      title: m.connection_quality_dropped_title(),
      summary: m.connection_quality_dropped_summary({ percent: String(Math.round(dropped)) }),
      steps: [
        m.connection_quality_step_close_programs(),
        m.connection_quality_step_hardware_acceleration(),
      ],
    };
  }

  return { status: "good" };
}

const reportValue = (value: number | null, unit: string) =>
  value === null ? "-" : `${oneDecimal(value)} ${unit}`;

export function reportText(points: Point[], last: RawSample | null, verdict: Verdict) {
  const range = (metric: Metric, unit: string) => {
    const values = points.map(point => point[metric]).filter(value => value !== null);
    if (values.length === 0) return "-";
    return `median ${reportValue(median(values), unit)}, max ${reportValue(Math.max(...values), unit)}`;
  };
  const seconds =
    points.length > 1 ? Math.round((points[points.length - 1].at - points[0].at) / 1000) : 0;
  const lost = sum(points, "lost");
  const droppedFrames = sum(points, "dropped");
  return [
    `JetKVM connection report (${seconds} s, ${points.length} samples)`,
    `Verdict: ${verdict.status === "problem" ? verdict.title : verdict.status}`,
    `Path: ${last?.relayed ? "relayed" : "direct"}`,
    `Video: ${last?.codec ?? "-"} ${last?.width ?? "-"}x${last?.height ?? "-"}`,
    `Round-trip time: ${range("rttMs", "ms")}`,
    `Jitter: ${range("jitterMs", "ms")}`,
    `Playback delay: ${range("playbackDelayMs", "ms")}`,
    `Packet loss: ${oneDecimal(percent(lost, lost + sum(points, "received")))} % (${lost} packets)`,
    `Frames per second: ${range("fps", "fps")}`,
    `Dropped frames: ${oneDecimal(percent(droppedFrames, droppedFrames + sum(points, "decoded")))} % (${droppedFrames} frames)`,
    `Bitrate: ${range("kbps", "kbps")}`,
    `Browser: ${typeof navigator === "undefined" ? "-" : navigator.userAgent}`,
  ].join("\n");
}
