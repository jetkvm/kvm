// The extra CA file of the simulated device in the lab.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import { beforeEach, test } from "node:test";

const source = readFileSync(new URL("../src/lab/device/extraCa.ts", import.meta.url), "utf8");
const { createExtraCa, demoPem, extraCaFile } = await import(
  `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source)).toString("base64")}`
);

let storage;
beforeEach(() => {
  storage = new Map();
  globalThis.window = {
    sessionStorage: {
      getItem: key => storage.get(key) ?? null,
      setItem: (key, value) => storage.set(key, String(value)),
      removeItem: key => storage.delete(key),
    },
  };
});

// A page load: the scenario's own file, then whatever the lab remembers.
function load(scenario, { tokens = [], rebooted = false, patch = {} } = {}) {
  const values = { getExtraCA: extraCaFile(tokens, patch) };
  return createExtraCa(values, scenario, rebooted);
}

const save = (device, token) => {
  const pem = demoPem(token);
  const { certificates } = device.actions.checkExtraCA({ pem });
  device.actions.setExtraCA({ pem, fingerprints: certificates.map(cert => cert.fingerprint) });
};

const summary = device => {
  const { status, certificates, restartNeeded, loaded } = device.actions.getExtraCA();
  return { status, subjects: certificates.map(cert => cert.subject), restartNeeded, loaded };
};

const saved = {
  status: "ok",
  subjects: ["CN=Example Internal Root CA, O=Example"],
  restartNeeded: true,
  loaded: 0,
};
const active = { ...saved, restartNeeded: false, loaded: 1 };

test("a saved file survives reloads and reboots", () => {
  save(load("default"), "ROOTAAA");
  assert.deepEqual(summary(load("default")), saved);
  assert.deepEqual(summary(load("default")), saved);
  assert.deepEqual(summary(load("default", { rebooted: true })), active);
  assert.deepEqual(summary(load("default")), active);
  assert.deepEqual(summary(load("default", { rebooted: true })), active);
});

test("a removal survives reloads and reboots", () => {
  load("extra-ca-saved", { tokens: ["ROOTAAA"] }).actions.removeExtraCA();
  const reload = options => summary(load("extra-ca-saved", { tokens: ["ROOTAAA"], ...options }));
  const removed = { status: "absent", subjects: [], restartNeeded: true, loaded: 1 };
  assert.deepEqual(reload(), removed);
  assert.deepEqual(reload({ rebooted: true }), { ...removed, restartNeeded: false, loaded: 0 });
  assert.deepEqual(reload(), { ...removed, restartNeeded: false, loaded: 0 });
});

test("a reboot activates a file that the scenario starts with as pending", () => {
  const pending = { tokens: ["ROOTAAA"], patch: { restartNeeded: true, loaded: 0 } };
  assert.deepEqual(summary(load("extra-ca-pending", { ...pending, rebooted: true })), active);
  assert.deepEqual(summary(load("extra-ca-pending", pending)), active);
});

test("each scenario has its own file", () => {
  save(load("default"), "ROOTAAA");
  assert.equal(summary(load("password")).status, "absent");
  load("password").actions.removeExtraCA();
  assert.deepEqual(summary(load("default")), saved);
});

test("loading a scenario anew forgets its saved file and no other", () => {
  save(load("password"), "ROOTAAA");
  const device = load("default");
  save(device, "ROOTAAA");
  device.reset("default");
  assert.equal(summary(load("default")).status, "absent");
  assert.deepEqual(summary(load("password")), saved);

  device.reset("password");
  assert.equal(summary(load("password")).status, "absent");
  save(device, "ROOTAAA"); // now belongs to the scenario that was loaded
  assert.equal(summary(load("password")).status, "ok");
  assert.equal(summary(load("default")).status, "absent");
});
