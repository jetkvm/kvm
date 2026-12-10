// Unit checks for the paste helpers: which key events are the client's paste
// shortcuts and clipboard chords, and pastes that run one after another until
// a cancel drops the ones not yet finished.
// Run from ui/: node tests/keyboard-paste.mjs
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { rolldown } from "rolldown";

const bundle = await rolldown({
  input: fileURLToPath(new URL("../src/keyboardPaste.ts", import.meta.url)),
});
const { output } = await bundle.generate({ format: "esm" });
await bundle.close();
const { clipboardChord, createPasteQueue, isClientPasteShortcut } = await import(
  `data:text/javascript;base64,${Buffer.from(output[0].code).toString("base64")}`
);

const key = o => ({
  key: "",
  code: "",
  ctrlKey: false,
  shiftKey: false,
  altKey: false,
  metaKey: false,
  ...o,
});
const ctrlV = key({ key: "v", code: "KeyV", ctrlKey: true });
const ctrlShiftV = key({ key: "V", code: "KeyV", ctrlKey: true, shiftKey: true });
const cmdV = key({ key: "v", code: "KeyV", metaKey: true });
const cmdShiftV = key({ key: "v", code: "KeyV", metaKey: true, shiftKey: true });
const ctrlShiftC = key({ key: "C", code: "KeyC", ctrlKey: true, shiftKey: true });
const ctrlAltV = key({ key: "v", code: "KeyV", ctrlKey: true, altKey: true });
const ctrlC = key({ key: "c", code: "KeyC", ctrlKey: true });
const plainV = key({ key: "v", code: "KeyV" });
const dictationCtrlV = key({ key: "v", code: "", ctrlKey: true });

// Each shortcut pastes only when its own switch is on.
assert.equal(isClientPasteShortcut(ctrlV, true, false), true);
assert.equal(isClientPasteShortcut(ctrlV, false, true), false);
assert.equal(isClientPasteShortcut(ctrlShiftV, false, true), true);
assert.equal(isClientPasteShortcut(ctrlShiftV, true, false), false);
assert.equal(isClientPasteShortcut(cmdV, true, false), true);
assert.equal(isClientPasteShortcut(dictationCtrlV, true, false), true);

// What each key does with the clipboard: Ctrl+Shift+C copies and Ctrl+Shift+V
// pastes through OS Services; a paste switch makes its chord paste with or
// without OS Services; AltGr combinations and other keys reach the target.
const events = { ctrlV, ctrlShiftV, cmdV, cmdShiftV, ctrlShiftC, ctrlAltV, ctrlC, plainV };
const none = Object.fromEntries(Object.keys(events).map(name => [name, null]));
const cases = [
  ["no OS Services, switches off", [false, false, false], none],
  ["no OS Services, Ctrl+V on", [false, true, false], { ...none, ctrlV: "paste", cmdV: "paste" }],
  [
    "no OS Services, Ctrl+Shift+V on",
    [false, false, true],
    { ...none, ctrlShiftV: "paste", cmdShiftV: "paste" },
  ],
  [
    "OS Services, switches off",
    [true, false, false],
    { ...none, ctrlShiftV: "popover", cmdShiftV: "popover", ctrlShiftC: "copy" },
  ],
  [
    "OS Services, Ctrl+V on",
    [true, true, false],
    {
      ...none,
      ctrlV: "paste",
      cmdV: "paste",
      ctrlShiftV: "popover",
      cmdShiftV: "popover",
      ctrlShiftC: "copy",
    },
  ],
  [
    "OS Services, Ctrl+Shift+V on",
    [true, false, true],
    { ...none, ctrlShiftV: "paste", cmdShiftV: "paste", ctrlShiftC: "copy" },
  ],
];
for (const [name, [osServices, pasteOnCtrlV, pasteOnCtrlShiftV], expected] of cases) {
  const settings = { osServices, pasteOnCtrlV, pasteOnCtrlShiftV };
  const actual = Object.fromEntries(
    Object.entries(events).map(([event, e]) => [event, clipboardChord(e, settings)]),
  );
  assert.deepEqual(actual, expected, name);
}

const tick = () => new Promise(r => setTimeout(r, 0));
// A paste whose end the test decides.
function paste(log, name) {
  let finish, fail;
  const ended = new Promise((resolve, reject) => {
    finish = resolve;
    fail = reject;
  });
  const task = () => {
    log.push(name);
    return ended;
  };
  return { task, finish, fail };
}
const outcome = promise => {
  const seen = { value: "pending" };
  promise.then(
    value => (seen.value = value),
    error => (seen.value = `error: ${error.message}`),
  );
  return seen;
};

// A paste starts only once the one before it has finished.
{
  const queue = createPasteQueue();
  const started = [];
  const a = paste(started, "a");
  const b = paste(started, "b");
  const first = outcome(queue.run(a.task));
  const second = outcome(queue.run(b.task));
  await tick();
  assert.deepEqual(started, ["a"]);
  a.finish();
  await tick();
  assert.deepEqual(started, ["a", "b"]);
  assert.equal(first.value, true);
  b.finish();
  await tick();
  assert.equal(second.value, true);
}

// A failed paste reports its error and the next one still runs.
{
  const queue = createPasteQueue();
  const started = [];
  const a = paste(started, "a");
  const b = paste(started, "b");
  const first = outcome(queue.run(a.task));
  const second = outcome(queue.run(b.task));
  await tick();
  a.fail(new Error("no device"));
  await tick();
  assert.equal(first.value, "error: no device");
  assert.deepEqual(started, ["a", "b"]);
  b.finish();
  await tick();
  assert.equal(second.value, true);
}

// A cancel drops the pastes waiting, and the one it stopped is not a failure.
{
  const queue = createPasteQueue();
  const started = [];
  const a = paste(started, "a");
  const b = paste(started, "b");
  const first = outcome(queue.run(a.task));
  const second = outcome(queue.run(b.task));
  await tick();
  queue.cancel();
  a.fail(new Error("The paste did not finish on the device"));
  await tick();
  assert.equal(first.value, false);
  assert.equal(second.value, false);
  assert.deepEqual(started, ["a"]);
}

// A paste a cancel stopped counts as dropped also when its end is reported
// as an ordinary end.
{
  const queue = createPasteQueue();
  const a = paste([], "a");
  const first = outcome(queue.run(a.task));
  await tick();
  queue.cancel();
  a.finish();
  await tick();
  assert.equal(first.value, false);
}

// After a cancel a new paste starts at once, even when the stopped one never
// reports its end.
{
  const queue = createPasteQueue();
  const started = [];
  const stuck = paste(started, "stuck");
  const next = paste(started, "next");
  const first = outcome(queue.run(stuck.task));
  await tick();
  queue.cancel();
  const second = outcome(queue.run(next.task));
  await tick();
  assert.deepEqual(started, ["stuck", "next"]);
  next.finish();
  await tick();
  assert.equal(second.value, true);
  assert.equal(first.value, "pending");
}

console.log(
  "Paste helpers: paste shortcuts, clipboard chords, pastes in order, failures and cancels: OK",
);
