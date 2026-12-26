import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";

import { rolldown } from "rolldown";

const bundle = await rolldown({
  input: fileURLToPath(new URL("../src/webrtc/pictureSchedule.ts", import.meta.url)),
});
const { output } = await bundle.generate({ format: "esm" });
await bundle.close();
const { PictureSchedule, keepPictureSchedule } = await import(
  `data:text/javascript;base64,${Buffer.from(output[0].code).toString("base64")}`
);

const ticksAt = (hz, count = 61) =>
  Array.from({ length: count }, (_, index) => 500 + (index * 1000) / hz);

// A sender that captures at the schedule's times and a screen, both simulated.
// late(n) is how late picture n arrives, in ms. Returns when each picture
// arrived, as a phase of the screen's refresh, and the refresh it arrived in.
// With every, the sender captures only each nth picture.
function run({ hz, seconds, late = () => 0, start = 0, platform = "other", every = 1 }) {
  const refresh = 1000 / hz;
  const ticks = ticksAt(hz);
  const schedule = PictureSchedule.fromTicks(ticks, platform);
  const travel = 23;
  let capture = ticks.at(-1) + start;
  const arrivals = [];
  const shifts = [];
  for (let n = 0; capture < ticks.at(-1) + seconds * 1000; n++) {
    const arrival = capture + travel + late(n);
    arrivals.push(arrival);
    const steer = shift => {
      if (shift === undefined) return;
      shifts.push({ at: arrival, shift });
      capture += shift / 1000;
    };
    steer(schedule.picture(arrival));
    if (schedule.stepDue(arrival)) {
      const next = ticks[0] + Math.ceil((arrival - ticks[0]) / refresh) * refresh;
      assert.ok(schedule.tick(next - refresh, next));
      steer(schedule.step(next));
    }
    capture += (every * schedule.periodUs) / 1000;
  }
  return arrivals.map(arrival => (arrival - ticks[0]) / refresh);
}

const phase = position => position - Math.floor(position);

// When Chrome draws, as a part of the picture period after the refresh, and how
// long before that the pictures must arrive.
for (const [hz, platform, deadline] of [
  [59.94, "other", 0.75],
  [60, "windows", 0.75],
  [75, "other", 0.75],
  [120, "other", 0.75],
  [120, "windows", 1.15],
  [240, "other", 0.375],
  [60, "mac", 1.15],
]) {
  for (const start of [0, 3, 9, 15]) {
    const settled = run({ hz, start, platform, seconds: 6 }).slice(-100);
    for (const position of settled) {
      const before = phase(deadline - position / (hz === 240 ? 2 : 1));
      assert.ok(before > 0.3 && before < 0.55, `${hz} Hz from ${start} ms: ${before} early`);
    }
  }
}

for (const every of [2, 4, 6]) {
  const settled = run({ hz: 60, start: 9, seconds: 12, every }).slice(-20);
  for (const position of settled) {
    const before = phase(0.75 - position);
    assert.ok(before > 0.3 && before < 0.55, `${60 / every} pictures a second: ${before} early`);
  }
}

assert.equal(PictureSchedule.fromTicks(ticksAt(144), "other"), undefined);
assert.equal(PictureSchedule.fromTicks(ticksAt(165), "other"), undefined);
assert.equal(PictureSchedule.fromTicks(ticksAt(240), "other").periodUs, 8333);
assert.equal(
  PictureSchedule.fromTicks(
    ticksAt(60).filter((_, i) => i % 7 !== 3),
    "other",
  ).periodUs,
  16667,
);

// A late picture comes together with the next one: a refresh without a picture
// must follow soon.
for (const [hz, delay] of [
  [60, 14],
  [120, 7],
]) {
  const lateAt = 200;
  const positions = run({ hz, seconds: 6, late: n => (n === lateAt ? delay : 0) });
  const refreshes = positions.map(position => Math.floor(position + 0.45));
  const gapAfter = refreshes.findIndex((r, n) => n > lateAt + 1 && r - refreshes[n - 1] > 1);
  assert.ok(gapAfter > lateAt && gapAfter - lateAt < 10, `${hz} Hz: gap at picture ${gapAfter}`);
}

// Jitter of more than a refresh makes pictures collide all the time. The
// skips stay few.
{
  let seed = 1;
  const random = () => (seed = (seed * 16807) % 2147483647) / 2147483647;
  for (const hz of [60, 120]) {
    const count = run({ hz, seconds: 20, late: () => random() * 30 }).length;
    assert.ok(count > 0.95 * hz * 20, `${hz} Hz: ${count} pictures in 20 s`);
  }
}

// The page moved to a screen with another refresh rate.
{
  for (const [from, to, platform] of [
    [60, 144, "other"],
    [60, 120, "other"],
    [120, 60, "other"],
    [60, 120, "mac"],
    [120, 60, "mac"],
    [120, 144, "other"],
    [120, 100, "other"],
    [60, 72, "mac"],
  ]) {
    const schedule = PictureSchedule.fromTicks(ticksAt(from), platform);
    let time = ticksAt(from).at(-1);
    let fits = true;
    for (let i = 0; i < 10 && fits; i++) {
      time += 500;
      fits = schedule.tick(time, time + 1000 / to);
    }
    assert.equal(fits, false, `from ${from} Hz to ${to} Hz (${platform})`);
  }
}

// Chrome on a Mac slows the refresh of a page without input to 30 Hz and 15 Hz.
{
  for (const [screen, periodUs] of [
    [60, 16667],
    [120, 8333],
  ]) {
    const schedule = PictureSchedule.fromTicks(ticksAt(screen), "mac");
    let time = ticksAt(screen).at(-1);
    for (const hz of [30, 15, screen]) {
      for (let i = 0; i < 10; i++) {
        time += 500;
        assert.ok(schedule.tick(time, time + 1000 / hz), `${hz} Hz on a ${screen} Hz Mac`);
      }
    }
    assert.equal(schedule.periodUs, periodUs);
  }
  for (const hz of [30, 15]) {
    assert.equal(PictureSchedule.fromTicks(ticksAt(hz), "mac").periodUs, 16667);
  }
  assert.equal(PictureSchedule.fromTicks(ticksAt(50), "mac").periodUs, 20000);
  assert.equal(PictureSchedule.fromTicks(ticksAt(30), "other").periodUs, 33333);
}

// Runs keepPictureSchedule on a simulated clock, and returns what it sent.
async function keep({ hzAt, seconds }) {
  const real = { setTimeout, performance, requestAnimationFrame: globalThis.requestAnimationFrame };
  let now = 0;
  let events = [];
  const at = (time, run) => events.push({ time, run });
  const refresh = () => 1000 / hzAt(now);
  globalThis.performance = { now: () => now, timeOrigin: 1e12 };
  globalThis.setTimeout = (run, ms) => at(now + ms, run);
  globalThis.requestAnimationFrame = run => {
    const tick = (Math.floor(now / refresh() + 1e-6) + 1) * refresh();
    at(tick, () => run(tick));
  };
  let shift = 0;
  let arrival;
  const sent = [];
  const picture = () => {
    arrival = now;
    const next = 1000 / 60 + shift / 1000;
    shift = 0;
    at(now + next, picture);
  };
  at(3, picture);
  const abort = new AbortController();
  const done = keepPictureSchedule(
    { getSynchronizationSources: () => (arrival === undefined ? [] : [{ timestamp: arrival }]) },
    (periodUs, shiftUs) => {
      shift += shiftUs;
      sent.push({ time: now, periodUs, shiftUs });
    },
    abort.signal,
    "other",
  );
  let ended = false;
  void done.then(() => (ended = true));
  while (!ended) {
    if (now > seconds * 1000) abort.abort();
    events.sort((a, b) => a.time - b.time);
    const event = events.shift();
    now = event.time;
    event.run();
    await new Promise(resolve => setImmediate(resolve));
  }
  Object.assign(globalThis, real);
  return sent;
}

// The page cannot see each queue, so a picture is left out at least each 60
// pictures, also while the schedule measures the refresh.
{
  const sent = await keep({ hzAt: () => 60, seconds: 12 });
  const skips = sent.filter(s => s.periodUs > 0 && s.shiftUs === s.periodUs).map(s => s.time);
  const intervals = skips.slice(1).map((time, index) => time - skips[index]);
  assert.ok(
    skips.length > 8 && Math.max(...intervals) < 1200,
    `skips at ${skips.map(Math.round).join(" ")}`,
  );
}

// The page goes to a screen that cannot have a schedule, and comes back.
{
  const sent = await keep({ hzAt: now => (now > 4000 && now < 8000 ? 144 : 60), seconds: 16 });
  const periods = sent.map(s => s.periodUs).filter((p, i, all) => p !== all[i - 1]);
  assert.deepEqual(periods, [16667, 0, 16667]);
}
