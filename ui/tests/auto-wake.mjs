import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";

const source = readFileSync(new URL("../src/diagnosis/autoWake.ts", import.meta.url), "utf8");
const { createAutoWake } = await import(
  `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source)).toString("base64")}`
);

const connected = { rpcOpen: true, peerConnected: true };

function wakesFor(states) {
  const autoWake = createAutoWake();
  let wakes = 0;
  for (const facts of states) autoWake(facts, () => wakes++);
  return wakes;
}

assert.equal(
  wakesFor([
    { ...connected, hdmiState: "connecting" },
    { ...connected, hdmiState: "no_signal" },
  ]),
  1,
  "a session that opens to no signal wakes the computer",
);

assert.equal(
  wakesFor([
    { ...connected, hdmiState: "no_signal" },
    { ...connected, hdmiState: "ready" },
    { ...connected, hdmiState: "no_signal" },
    { rpcOpen: false, peerConnected: false, hdmiState: "no_signal" },
    { ...connected, hdmiState: "no_signal" },
  ]),
  1,
  "the computer is woken one time only, also after a reconnect",
);

assert.equal(
  wakesFor([
    { ...connected, hdmiState: "ready" },
    { ...connected, hdmiState: "no_signal" },
  ]),
  0,
  "a signal lost after the session opened does not wake the computer",
);

for (const hdmiState of ["no_lock", "out_of_range"]) {
  assert.equal(wakesFor([{ ...connected, hdmiState }]), 0, `${hdmiState} has a signal to wake`);
}

assert.equal(
  wakesFor([
    { rpcOpen: false, peerConnected: true, hdmiState: "no_signal" },
    { rpcOpen: true, peerConnected: false, hdmiState: "no_signal" },
  ]),
  0,
  "nothing is sent before the session is open",
);

console.log("auto wake: ok");
