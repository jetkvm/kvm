// Unit checks for the paste helpers: pastes run one after another and a
// cancel drops the ones not yet finished.
// Run from ui/: node tests/keyboard-paste.mjs
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { rolldown } from "rolldown";

const bundle = await rolldown({
  input: fileURLToPath(new URL("../src/keyboardPaste.ts", import.meta.url)),
});
const { output } = await bundle.generate({ format: "esm" });
await bundle.close();
const { createPasteQueue } = await import(
  `data:text/javascript;base64,${Buffer.from(output[0].code).toString("base64")}`
);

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

console.log("Paste helpers: pastes in order, failures and cancels: OK");
