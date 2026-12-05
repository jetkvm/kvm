import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
const require = createRequire(new URL("../package.json", import.meta.url));
const ts = require("typescript");

const source = readFileSync(
  new URL("../src/connection/quality.ts", import.meta.url),
  "utf8",
).replace(
  'import { m } from "@localizations/messages.js";',
  "const m = new Proxy({}, { get: (_, key) => () => key });",
);
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 },
});
const { readSample, toPoint, appendPoint, series, assess, pathUsage } = await import(
  `data:text/javascript;base64,${Buffer.from(outputText).toString("base64")}`
);

const stats = ({ at, frames, packets = frames * 10, lost = 0, dropped = 0, rtt = 0.002 }) =>
  new Map(
    [
      { id: "T", type: "transport", selectedCandidatePairId: "pair-selected" },
      {
        id: "pair-selected",
        type: "candidate-pair",
        nominated: true,
        state: "succeeded",
        currentRoundTripTime: rtt,
        localCandidateId: "local",
        remoteCandidateId: "remote-host",
      },
      {
        id: "pair-old",
        type: "candidate-pair",
        nominated: true,
        state: "succeeded",
        currentRoundTripTime: 0.9,
        localCandidateId: "local",
        remoteCandidateId: "remote-relay",
      },
      { id: "local", type: "local-candidate", candidateType: "host" },
      { id: "remote-host", type: "remote-candidate", candidateType: "host", address: "10.0.0.2" },
      { id: "remote-relay", type: "remote-candidate", candidateType: "relay", address: "1.2.3.4" },
      { id: "codec", type: "codec", mimeType: "video/H264" },
      {
        id: "video",
        type: "inbound-rtp",
        kind: "video",
        timestamp: at,
        codecId: "codec",
        jitter: 0.001,
        bytesReceived: packets * 1000,
        packetsReceived: packets,
        packetsLost: lost,
        framesDecoded: frames,
        framesDropped: dropped,
      },
    ].map(report => [report.id, report]),
  );

const sample = fields => readSample(stats(fields), fields.at);
const points = samples =>
  samples.slice(1).reduce((all, current, index) => {
    const point = toPoint(samples[index], current);
    return point ? appendPoint(all, point) : all;
  }, []);

const selected = sample({ at: 0, frames: 0 });
assert.equal(selected.rtt, 0.002, "the round-trip time comes from the selected pair");
assert.equal(selected.relayed, false, "an old nominated relay pair does not mark the path relayed");
assert.equal(selected.remoteAddress, "10.0.0.2");
assert.equal(selected.codec, "H.264");

const latePoll = points([
  sample({ at: 0, frames: 0 }),
  sample({ at: 1000, frames: 60 }),
  sample({ at: 3000, frames: 180 }),
]);
assert.deepEqual(
  latePoll.map(point => point.fps),
  [60, 60],
  "a late poll gives the rate over its real interval",
);
assert.ok(
  series(latePoll, "fps").every(point => point.value !== null),
  "a late poll leaves no hole in the line",
);

const stalled = points([
  sample({ at: 0, frames: 0 }),
  sample({ at: 1000, frames: 60 }),
  sample({ at: 2000, frames: 60 }),
]);
assert.equal(stalled[1].fps, 0, "a second without frames is 0 fps");

const oldLoss = points([
  sample({ at: 0, frames: 0, lost: 100 }),
  sample({ at: 1000, frames: 60, lost: 100 }),
  sample({ at: 2000, frames: 120, lost: 160 }),
]);
assert.equal(oldLoss[0].lossPercent, 0, "packets lost before the interval do not count");
assert.ok(Math.abs(oldLoss[1].lossPercent - (60 / 660) * 100) < 1e-9);

assert.equal(
  toPoint(sample({ at: 0, frames: 500 }), sample({ at: 1000, frames: 10 })),
  null,
  "counters that start over give no point",
);

const hiddenTab = points([
  sample({ at: 0, frames: 0 }),
  sample({ at: 1000, frames: 60 }),
  sample({ at: 31_000, frames: 1860, lost: 500 }),
  sample({ at: 32_000, frames: 1920, lost: 500 }),
]);
assert.deepEqual(
  series(hiddenTab, "fps").map(point => point.value),
  [60, null, 60],
  "a long pause breaks the line",
);
assert.equal(
  hiddenTab.reduce((total, point) => total + point.lost, 0),
  0,
  "packets lost during a long pause are not charged to the first second after it",
);

const withoutTransport = stats({ at: 0, frames: 0 });
withoutTransport.delete("T");
withoutTransport.get("pair-selected").selected = true;
assert.equal(
  readSample(withoutTransport, 0).relayed,
  false,
  "without transport stats, the pair marked selected wins over a later nominated pair",
);

const stalledDelay = [
  { at: 1000, playbackDelayMs: 12 },
  { at: 2000, playbackDelayMs: null },
  { at: 3000, playbackDelayMs: 14 },
];
assert.deepEqual(
  series(stalledDelay, "playbackDelayMs").map(point => point.value),
  [12, 14],
  "a second without a value does not hide the samples next to it",
);

const steady = overrides => {
  const samples = [];
  for (let second = 0; second <= 12; second += 1) {
    samples.push(
      sample({
        at: second * 1000,
        frames: second * 60,
        packets: second * 600,
        lost: second * (overrides.lostPerSecond ?? 0),
        dropped: second * (overrides.droppedPerSecond ?? 0),
        rtt: overrides.rtt ?? 0.002,
      }),
    );
  }
  return points(samples);
};
const verdict = (overrides, relayed = false) => {
  const result = assess(steady(overrides), relayed);
  return `${result.status}:${result.question ?? ""}`;
};

assert.equal(assess(steady({}).slice(0, 4), false).status, "waiting");
assert.equal(verdict({}), "good:");
assert.equal(verdict({ lostPerSecond: 5 }), "good:", "0.8% loss is under the limit");
assert.equal(verdict({ lostPerSecond: 12 }), "problem:2");
assert.equal(verdict({ rtt: 0.2, lostPerSecond: 12 }), "problem:1", "the earliest question wins");
assert.equal(verdict({ droppedPerSecond: 10 }), "problem:4");
assert.equal(
  assess(steady({ rtt: 0.2 }), true).summary,
  "connection_quality_slow_relayed_summary",
  "a slow relayed path names the relay",
);

const baselines = new Map();
const usage = (pathId, pathBytesReceived) =>
  pathUsage(baselines, { pathId, pathBytesReceived, pathBytesSent: 0 }).bytesReceived;
assert.deepEqual(
  [usage("A", 1000), usage("A", 1500), usage("B", 200), usage("A", 1700), usage("B", 150)],
  [1000, 500, 200, 200, 0],
  "relay usage counts each path from its own baseline and is never negative",
);

console.log("connection-quality: ok");
