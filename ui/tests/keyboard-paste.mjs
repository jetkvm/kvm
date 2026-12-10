// Unit checks for the paste helpers: which key events are the client's paste
// shortcuts and clipboard chords, a dictation tool's paste or typed text; the
// text a field gained and text collected from pieces; the characters a paste
// skips; and pastes that run one after another until a cancel drops the ones
// not yet finished.
// Run from ui/: node tests/keyboard-paste.mjs
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { rolldown } from "rolldown";

async function load(path) {
  const bundle = await rolldown({ input: fileURLToPath(new URL(path, import.meta.url)) });
  const { output } = await bundle.generate({ format: "esm" });
  await bundle.close();
  return import(`data:text/javascript;base64,${Buffer.from(output[0].code).toString("base64")}`);
}
const { missingChars } = await load("../src/keyboardLayouts.ts");
const {
  clipboardChord,
  collectText,
  createPasteQueue,
  insertedText,
  isClientPasteShortcut,
  isInjectedPasteChord,
  isTypedCharacter,
} = await load("../src/keyboardPaste.ts");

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

// A dictation tool's Ctrl+V has no key code; a person's does.
assert.equal(isInjectedPasteChord(dictationCtrlV), true);
assert.equal(isInjectedPasteChord(ctrlV), false);
assert.equal(isInjectedPasteChord(key({ ...dictationCtrlV, shiftKey: true })), false);

// Simulated typing carries a character and no key code.
assert.equal(isTypedCharacter(key({ key: "a" })), true);
assert.equal(isTypedCharacter(key({ key: "Enter" })), true);
assert.equal(isTypedCharacter(key({ key: "😀" })), true);
assert.equal(isTypedCharacter(key({ key: "Process" })), false);
assert.equal(isTypedCharacter(key({ key: "a", code: "KeyA" })), false);
assert.equal(isTypedCharacter(key({ key: "a", ctrlKey: true })), false);

// What each key does with the clipboard: Ctrl+Shift+C copies and Ctrl+Shift+V
// pastes through OS Services; a paste switch makes its chord paste with or
// without OS Services; a dictation tool's Ctrl+V is its own case whatever the
// switches say; AltGr combinations and other keys reach the target.
const events = {
  ctrlV,
  ctrlShiftV,
  cmdV,
  cmdShiftV,
  ctrlShiftC,
  ctrlAltV,
  ctrlC,
  plainV,
  dictationCtrlV,
};
const none = {
  ...Object.fromEntries(Object.keys(events).map(name => [name, null])),
  dictationCtrlV: "injected",
};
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

// The characters a paste skips are those the device's layout cannot type,
// each named once; a newline, also a Windows one, is typed as Enter.
const layout = {
  id: "test",
  name: "Test",
  template: "ansi",
  keys: {},
  chars: {
    H: [{ key: "KeyH", modifiers: ["ShiftLeft"] }],
    i: [{ key: "KeyI" }],
    "\n": [{ key: "Enter" }],
  },
};
assert.deepEqual(missingChars(layout, "Hi\r\n€€"), ["€"]);
assert.deepEqual(missingChars(layout, "Hi\n"), []);

// A field's new text is what was added at its end; a value a tool replaced is
// new as a whole.
assert.equal(insertedText("", "Hello"), "Hello");
assert.equal(insertedText("Hello", "Hello world"), " world");
assert.equal(insertedText("Hello world", "Replaced"), "Replaced");
assert.equal(insertedText("Same", "Same"), "");

// Pieces that arrive close together are handed on once, as one text.
{
  const sleep = ms => new Promise(r => setTimeout(r, ms));
  const batches = [];
  const collect = collectText(text => batches.push(text), 200);
  collect("Hel");
  collect("lo");
  await sleep(20);
  collect(" world");
  assert.deepEqual(batches, []);
  await sleep(400);
  assert.deepEqual(batches, ["Hello world"]);
  collect("\n");
  await sleep(400);
  assert.deepEqual(batches, ["Hello world", "\n"]);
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
  "Paste helpers: paste shortcuts, clipboard chords, injected paste, typed characters, inserted and collected text, skipped characters, pastes in order, cancels: OK",
);
