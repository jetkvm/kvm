import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import { test } from "node:test";

const source = readFileSync(new URL("../src/utils/timeAgo.ts", import.meta.url), "utf8");
const outputText = stripTypeScriptTypes(source);
const { timeAgoPart } = await import(
  `data:text/javascript;base64,${Buffer.from(outputText).toString("base64")}`
);

test("a time is counted in the largest unit it reaches", () => {
  assert.deepEqual(timeAgoPart(-42), { value: -42, unit: "seconds" });
  assert.deepEqual(timeAgoPart(-5 * 60), { value: -5, unit: "minutes" });
  assert.deepEqual(timeAgoPart(-3 * 3600), { value: -3, unit: "hours" });
  assert.deepEqual(timeAgoPart(2 * 86400), { value: 2, unit: "days" });
});

test("a time that rounds up to the next unit is shown in that unit", () => {
  assert.deepEqual(timeAgoPart(-59.6), { value: -1, unit: "minutes" });
  assert.deepEqual(timeAgoPart(-3590), { value: -1, unit: "hours" });
  assert.deepEqual(timeAgoPart(-86_399), { value: -1, unit: "days" });
  assert.deepEqual(timeAgoPart(6.9 * 86400), { value: 1, unit: "weeks" });
});

test("a time just short of rounding up stays in the smaller unit", () => {
  assert.deepEqual(timeAgoPart(-3569), { value: -59, unit: "minutes" });
});

test("past and future half units pick the same unit", () => {
  assert.deepEqual(timeAgoPart(59.5), { value: 1, unit: "minutes" });
  assert.deepEqual(timeAgoPart(-59.5), { value: -1, unit: "minutes" });
});
