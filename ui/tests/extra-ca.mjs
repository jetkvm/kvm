import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import { test } from "node:test";

const source = readFileSync(new URL("../src/utils/extraCa.ts", import.meta.url), "utf8");
const {
  EXTRA_CA_WARNING_DAYS,
  clockOffset,
  expiryOf,
  hasExpired,
  inputBytes,
  notCaCount,
  usableCertificates,
  latestOnly,
  canReplace,
  showsEditor,
} = await import(
  `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source)).toString("base64")}`
);

const now = Date.parse("2030-06-15T12:00:00Z");
const DAY = 86_400_000;
const at = ms => new Date(now + ms).toISOString();
const cert = (notAfter, notBefore = at(-DAY)) => ({ notBefore, notAfter });

test("a certificate that expires in more than 30 days is plainly valid", () => {
  assert.deepEqual(expiryOf(cert(at(31 * DAY)), now), { kind: "valid" });
  assert.deepEqual(expiryOf(cert(at(5 * 365 * DAY)), now), { kind: "valid" });
});

test("a certificate that expires within 30 days warns, counting days up", () => {
  assert.equal(EXTRA_CA_WARNING_DAYS, 30);
  assert.deepEqual(expiryOf(cert(at(30 * DAY)), now), { kind: "soon", days: 30 });
  assert.deepEqual(expiryOf(cert(at(12 * DAY - 1000)), now), { kind: "soon", days: 12 });
  assert.deepEqual(expiryOf(cert(at(3 * 3_600_000)), now), { kind: "soon", days: 1 });
});

test("an expired certificate says how many whole days ago, 0 for today", () => {
  assert.deepEqual(expiryOf(cert(at(0)), now), { kind: "expired", days: 0 });
  assert.deepEqual(expiryOf(cert(at(-3 * 3_600_000)), now), { kind: "expired", days: 0 });
  assert.deepEqual(expiryOf(cert(at(-20 * DAY - 1000)), now), { kind: "expired", days: 20 });
});

test("an unreadable date is unknown, not valid", () => {
  assert.deepEqual(expiryOf(cert("not a date"), now), { kind: "unknown" });
});

test("a certificate that is not valid yet says so, and expiry wins over it", () => {
  const from = at(2 * DAY);
  assert.deepEqual(expiryOf(cert(at(400 * DAY), from), now), { kind: "future", from });
  assert.deepEqual(expiryOf(cert(at(-DAY), from), now), { kind: "expired", days: 1 });
});

test("the device clock decides, not the browser clock", () => {
  // The browser is two days behind the device.
  const browser = now - 2 * DAY;
  const offset = clockOffset(at(0), browser);
  assert.equal(offset, 2 * DAY);
  const cert1 = cert(at(-DAY), at(-100 * DAY));
  assert.equal(expiryOf(cert1, browser).kind, "soon");
  assert.equal(expiryOf(cert1, browser + offset).kind, "expired");
  assert.equal(clockOffset("garbage", browser), 0);
});

test("the size is counted in UTF-8 bytes, and only certificates without a problem count as used", () => {
  assert.equal(inputBytes("abc"), 3);
  assert.equal(inputBytes("é"), 2);
  assert.deepEqual(
    usableCertificates([{ fingerprint: "a" }, { fingerprint: "b", problem: "not_ca" }]),
    [{ fingerprint: "a" }],
  );
});

test("a read that was under way when the file changed does not count", () => {
  const reads = latestOnly();
  const first = reads.take();
  assert.equal(first(), true);
  reads.invalidate(); // a save or remove answered
  assert.equal(first(), false);
  const second = reads.take();
  assert.equal(second(), true);
  const third = reads.take();
  assert.equal(second(), false);
  assert.equal(third(), true);
});

test("a usable file is replaced only when asked, without removing it first", () => {
  const usable = { status: "ok", canRemove: true };
  assert.equal(canReplace(usable), true);
  assert.equal(showsEditor(usable, false), false);
  assert.equal(showsEditor(usable, true), true);
  assert.equal(showsEditor({ status: "absent", canRemove: false }, false), true);
  assert.equal(showsEditor({ status: "unusable", canRemove: true }, false), true);
  assert.equal(showsEditor({ status: "unusable", canRemove: false }, true), false);
});

test("expired and not-a-CA certificates are found in a list", () => {
  const good = { ...cert(at(400 * DAY)), isCA: true };
  const old = { ...cert(at(-DAY)), isCA: true };
  const leaf = { ...cert(at(400 * DAY)), isCA: false };
  assert.equal(hasExpired([good, leaf], now), false);
  assert.equal(hasExpired([good, old], now), true);
  assert.equal(notCaCount([good, leaf, leaf]), 2);
  assert.equal(notCaCount([]), 0);
});
