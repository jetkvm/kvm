import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { test } from "node:test";
const require = createRequire(new URL("../package.json", import.meta.url));
const ts = require("typescript");

const source = readFileSync(new URL("../src/utils/uploadEta.ts", import.meta.url), "utf8");
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 },
});
const { addRateSample, remainingSeconds, remainingTime, uploadRate } = await import(
  `data:text/javascript;base64,${Buffer.from(outputText).toString("base64")}`
);

const MB = 1024 * 1024;

function feed(samples, start, end, bytesPerSecond, bytes) {
  for (let time = start; time <= end; time += 500) {
    addRateSample(samples, time, bytes + ((time - start) / 1000) * bytesPerSecond);
  }
  return bytes + ((end - start) / 1000) * bytesPerSecond;
}

test("a resumed upload measures only the bytes sent in this attempt", () => {
  const samples = [];
  feed(samples, 0, 4000, 2 * MB, 700 * MB);
  assert.equal(uploadRate(samples, 4000), 2 * MB);
});

test("the rate follows the last 10 s and old readings are dropped", () => {
  const samples = [];
  const bytes = feed(samples, 0, 60_000, 4 * MB, 0);
  feed(samples, 60_500, 80_000, 1 * MB, bytes + 0.5 * MB);
  assert.equal(uploadRate(samples, 80_000), 1 * MB);
  assert.ok(samples.length <= 22, `kept ${samples.length} readings`);
});

test("a stall lowers the rate as time passes and gives 0 after a full window", () => {
  const samples = [];
  feed(samples, 0, 20_000, 2 * MB, 0);
  assert.equal(uploadRate(samples, 25_000), MB);
  assert.equal(uploadRate(samples, 30_000), 0);
  assert.equal(remainingSeconds(uploadRate(samples, 30_000), 100 * MB), null);
});

test("after a stall longer than the window, the rate counts only the last 10 s", () => {
  const samples = [];
  const bytes = feed(samples, 0, 20_000, 2 * MB, 0);
  feed(samples, 80_500, 85_000, 2 * MB, bytes + MB);
  const rate = uploadRate(samples, 85_000);
  assert.ok(rate > 0.85 * MB && rate <= MB, `rate ${rate / MB} MB/s`);
});

test("no time left when every byte is sent or the upload needs more than a day", () => {
  assert.equal(remainingSeconds(2 * MB, 0), null);
  assert.equal(remainingSeconds(40 * 1024, 4096 * MB), null);
});

test("time left rounds up to 5 s, then whole minutes, then hours and minutes", () => {
  assert.deepEqual(remainingTime(0), { unit: "s", seconds: 5 });
  assert.deepEqual(remainingTime(41), { unit: "s", seconds: 45 });
  assert.deepEqual(remainingTime(55), { unit: "s", seconds: 55 });
  assert.deepEqual(remainingTime(56), { unit: "min", minutes: 1 });
  assert.deepEqual(remainingTime(3569), { unit: "min", minutes: 59 });
  assert.deepEqual(remainingTime(3570), { unit: "h", hours: 1, minutes: 0 });
  assert.deepEqual(remainingTime(5 * 3600 + 20 * 60), { unit: "h", hours: 5, minutes: 20 });
});
