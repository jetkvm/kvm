// The display's two time windows and their writes (src/utils/displaySchedule.ts).
import assert from "node:assert/strict";
import { test } from "node:test";
import { isTimeOfDay, scheduleWithWindow, settingWriter } from "../src/utils/displaySchedule.ts";

const ZONES = ["Asia/Tokyo", "Europe/Stockholm", "UTC"];
// What the device answers before a schedule was stored: no window and no
// time zone.
const UNSET = {
  dim: { enabled: false, start: "20:00", end: "23:00" },
  off: { enabled: false, start: "22:00", end: "06:00" },
  timezone: "",
};

test("a window that is turned on keeps its times and leaves the other window as it is", () => {
  assert.deepEqual(scheduleWithWindow(UNSET, "dim", { enabled: true }, ZONES, "UTC"), {
    dim: { enabled: true, start: "20:00", end: "23:00" },
    off: { enabled: false, start: "22:00", end: "06:00" },
    timezone: "UTC",
  });
  const dimmed = { ...UNSET, dim: { ...UNSET.dim, enabled: true }, timezone: "Asia/Tokyo" };
  assert.deepEqual(scheduleWithWindow(dimmed, "off", { enabled: true }, ZONES, "UTC"), {
    dim: { enabled: true, start: "20:00", end: "23:00" },
    off: { enabled: true, start: "22:00", end: "06:00" },
    timezone: "Asia/Tokyo",
  });
});

test("a new time changes one end of one window", () => {
  const on = { ...UNSET, off: { ...UNSET.off, enabled: true }, timezone: "UTC" };
  assert.deepEqual(scheduleWithWindow(on, "off", { end: "05:30" }, ZONES, "UTC"), {
    dim: { enabled: false, start: "20:00", end: "23:00" },
    off: { enabled: true, start: "22:00", end: "05:30" },
    timezone: "UTC",
  });
  assert.equal(scheduleWithWindow(on, "dim", { start: "19:15" }, ZONES, "UTC").dim.start, "19:15");
});

test("the first window that is turned on takes the browser's time zone", () => {
  assert.equal(
    scheduleWithWindow(UNSET, "off", { enabled: true }, ZONES, "Europe/Stockholm").timezone,
    "Europe/Stockholm",
  );
  assert.equal(
    scheduleWithWindow(UNSET, "dim", { enabled: true }, ZONES, "Asia/Tokyo").timezone,
    "Asia/Tokyo",
  );
});

test("a browser time zone that the device does not have gives a first schedule in UTC", () => {
  assert.equal(
    scheduleWithWindow(UNSET, "off", { enabled: true }, ZONES, "Asia/Calcutta").timezone,
    "UTC",
  );
  // The list has not arrived.
  assert.equal(
    scheduleWithWindow(UNSET, "off", { enabled: true }, [], "Europe/Stockholm").timezone,
    "UTC",
  );
});

test("a time zone that is set stays, also UTC and also when a window is turned on again", () => {
  const utc = { ...UNSET, timezone: "UTC" };
  assert.equal(
    scheduleWithWindow(utc, "dim", { enabled: true }, ZONES, "Europe/Stockholm").timezone,
    "UTC",
  );
  const on = { ...UNSET, off: { ...UNSET.off, enabled: true }, timezone: "Asia/Tokyo" };
  assert.equal(
    scheduleWithWindow(on, "dim", { enabled: true }, ZONES, "Europe/Stockholm").timezone,
    "Asia/Tokyo",
  );
});

test("Never turns one window off and keeps its times, the other window and the zone", () => {
  const both = {
    dim: { enabled: true, start: "19:00", end: "21:30" },
    off: { enabled: true, start: "23:30", end: "05:15" },
    timezone: "Asia/Tokyo",
  };
  assert.deepEqual(scheduleWithWindow(both, "off", { enabled: false }, ZONES, "UTC"), {
    ...both,
    off: { enabled: false, start: "23:30", end: "05:15" },
  });
  // A schedule without a zone stays without one while no window is on.
  assert.equal(scheduleWithWindow(UNSET, "dim", { start: "18:00" }, ZONES, "UTC").timezone, "");
});

test("a time field is stored only as a whole time of day", () => {
  for (const value of ["00:00", "06:05", "19:59", "23:59"]) assert.equal(isTimeOfDay(value), true);
  for (const value of ["", "6:05", "24:00", "12:60", "12:00:00", "12-00", " 12:00"]) {
    assert.equal(isTimeOfDay(value), false, value);
  }
});

// A page for settingWriter(): what the controls show, the notifications, and
// the writes on their way, which the test answers one by one.
function page() {
  const sent = [];
  const log = [];
  let shown;
  const writer = settingWriter({
    send: value => new Promise(resolve => sent.push({ value, answer: resolve })),
    show: value => {
      shown = value;
    },
    succeeded: () => log.push("stored"),
    failed: error => log.push(`failed: ${error}`),
  });
  // Lets the writer run after an answer.
  const settle = () => new Promise(resolve => setImmediate(resolve));
  return { writer, sent, log, settle, shown: () => shown };
}

test("an edit shows at once and is stored", async () => {
  const { writer, sent, log, settle, shown } = page();
  writer.read("found");
  assert.equal(shown(), "found");
  writer.write("A");
  assert.equal(shown(), "A");
  assert.deepEqual(
    sent.map(each => each.value),
    ["A"],
  );
  sent[0].answer(null);
  await settle();
  assert.equal(shown(), "A");
  assert.deepEqual(log, ["stored"]);
});

test("a refused edit shows the value that the device has", async () => {
  const { writer, sent, log, settle, shown } = page();
  writer.read("found");
  writer.write("A");
  sent[0].answer("Unknown time zone");
  await settle();
  assert.equal(shown(), "found");
  assert.deepEqual(log, ["failed: Unknown time zone"]);
});

test("an edit during a write waits for its answer, and the newest edit is sent", async () => {
  const { writer, sent, log, settle, shown } = page();
  writer.read("found");
  writer.write("A");
  writer.write("B");
  writer.write("C");
  assert.equal(shown(), "C");
  assert.deepEqual(
    sent.map(each => each.value),
    ["A"],
  );
  sent[0].answer(null);
  await settle();
  assert.deepEqual(
    sent.map(each => each.value),
    ["A", "C"],
  );
  assert.deepEqual(log, []);
  sent[1].answer(null);
  await settle();
  assert.equal(shown(), "C");
  assert.deepEqual(log, ["stored"]);
});

test("after a refused edit, a later edit that is stored stays on the page", async () => {
  const { writer, sent, log, settle, shown } = page();
  writer.read("found");
  writer.write("A");
  writer.write("B");
  sent[0].answer("refused");
  await settle();
  assert.equal(shown(), "B");
  sent[1].answer(null);
  await settle();
  assert.equal(shown(), "B");
  assert.deepEqual(log, ["failed: refused", "stored"]);
});

test("when the later edit fails, the page shows the edit that the device stored", async () => {
  const { writer, sent, log, settle, shown } = page();
  writer.read("found");
  writer.write("A");
  writer.write("B");
  sent[0].answer(null);
  await settle();
  // B is the one that could not be sent, or that the device refused.
  sent[1].answer("not sent");
  await settle();
  assert.equal(shown(), "A");
  assert.deepEqual(log, ["failed: not sent"]);
});

test("the answer to a read during a write is not shown over the edit", async () => {
  const { writer, sent, log, settle, shown } = page();
  writer.read("found");
  writer.write("A");
  writer.read("found");
  assert.equal(shown(), "A");
  sent[0].answer(null);
  await settle();
  assert.equal(shown(), "A");
  assert.deepEqual(log, ["stored"]);
});

test("a failed write shows what the device reported during it", async () => {
  const { writer, sent, settle, shown } = page();
  writer.read("found");
  writer.write("A");
  // Another page changed the setting; this page's read saw it.
  writer.read("other");
  sent[0].answer("refused");
  await settle();
  assert.equal(shown(), "other");
});

test("after a channel change, an answer to an old write changes nothing and edits are sent again", async () => {
  const { writer, sent, log, settle, shown } = page();
  writer.read("found");
  writer.write("A");
  writer.reset();
  writer.read("found");
  assert.equal(shown(), "found");
  writer.write("B");
  assert.deepEqual(
    sent.map(each => each.value),
    ["A", "B"],
  );
  sent[0].answer(null);
  await settle();
  assert.equal(shown(), "B");
  assert.deepEqual(log, []);
  sent[1].answer("refused");
  await settle();
  assert.equal(shown(), "found");
  assert.deepEqual(log, ["failed: refused"]);
});
