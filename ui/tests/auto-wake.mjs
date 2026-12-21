import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";

const source = readFileSync(new URL("../src/diagnosis/autoWake.ts", import.meta.url), "utf8");
const { createAutoWake } = await import(
  `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source)).toString("base64")}`
);

const open = { deviceId: "a", rpcOpen: true, peerConnected: true, paused: false };
const closed = { ...open, rpcOpen: false, peerConnected: false };

async function wakesFor(states, { sent = () => true } = {}) {
  const autoWake = createAutoWake();
  let wakes = 0;
  for (const facts of states) {
    autoWake(facts, async () => {
      wakes++;
      return sent(wakes);
    });
    await new Promise(resolve => setTimeout(resolve));
  }
  return wakes;
}

assert.equal(
  await wakesFor([
    { ...open, hdmiState: "connecting" },
    { ...open, hdmiState: "no_signal" },
  ]),
  1,
  "a session that opens to no signal wakes the computer",
);

assert.equal(
  await wakesFor([
    { ...open, hdmiState: "no_signal" },
    { ...open, hdmiState: "ready" },
    { ...open, hdmiState: "no_signal" },
    { ...closed, hdmiState: "no_signal" },
    { ...open, hdmiState: "no_signal" },
  ]),
  1,
  "the computer is woken one time only, also after a reconnect",
);

assert.equal(
  await wakesFor([
    { ...open, hdmiState: "ready" },
    { ...open, hdmiState: "no_signal" },
  ]),
  0,
  "a signal lost after the session opened does not wake the computer",
);

for (const hdmiState of ["no_lock", "out_of_range"]) {
  assert.equal(await wakesFor([{ ...open, hdmiState }]), 0, `${hdmiState} has a signal to wake`);
}

assert.equal(
  await wakesFor([
    { ...open, rpcOpen: false, hdmiState: "no_signal" },
    { ...open, peerConnected: false, hdmiState: "no_signal" },
    { ...open, paused: true, hdmiState: "no_signal" },
  ]),
  0,
  "nothing is sent before the session is open, or while another session has the device",
);

assert.equal(
  await wakesFor([
    { ...open, hdmiState: "ready" },
    { ...open, deviceId: "b", hdmiState: "no_signal" },
  ]),
  1,
  "each device of the page gets its own decision",
);

assert.equal(
  await wakesFor(
    [
      { ...open, hdmiState: "no_signal" },
      { ...open, hdmiState: "no_signal" },
      { ...open, hdmiState: "no_signal" },
    ],
    { sent: wakes => wakes > 1 },
  ),
  2,
  "a wake that the closed channel did not send is tried again",
);

console.log("auto wake: ok");
