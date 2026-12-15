import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { test } from "node:test";
const require = createRequire(new URL("../package.json", import.meta.url));
const ts = require("typescript");

const source = readFileSync(new URL("../src/utils/timeOfDay.ts", import.meta.url), "utf8");
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 },
});
const { parseTime, timeChoices, timeFormat } = await import(
  `data:text/javascript;base64,${Buffer.from(outputText).toString("base64")}`
);

const us = timeFormat("en-US");
const se = timeFormat("sv-SE");
const values = choices => choices.map(choice => choice.value);

test("the locale decides between a 12-hour and a 24-hour clock", () => {
  assert.equal(us.twelveHour, true);
  assert.equal(se.twelveHour, false);
  assert.match(us.format("20:00"), /^8:00\sPM$/);
  assert.equal(se.format("20:00"), "20:00");
  assert.equal(se.format("06:30"), "06:30");
  assert.equal(se.format("00:05"), "00:05");
  assert.match(us.format("00:05"), /^12:05\sAM$/);
  assert.match(us.format("12:00"), /^12:00\sPM$/);
});

test("a typed time with am or pm has one reading", () => {
  assert.deepEqual(parseTime("7:30pm", true), ["19:30"]);
  assert.deepEqual(parseTime("730 PM", true), ["19:30"]);
  assert.deepEqual(parseTime("7p", true), ["19:00"]);
  assert.deepEqual(parseTime("12am", true), ["00:00"]);
  assert.deepEqual(parseTime("12:15 p.m.", true), ["12:15"]);
  assert.deepEqual(parseTime("8 PM", true), ["20:00"]);
});

test("a typed hour without am or pm has two readings on a 12-hour clock, morning first", () => {
  assert.deepEqual(parseTime("7", true), ["07:00", "19:00"]);
  assert.deepEqual(parseTime("715", true), ["07:15", "19:15"]);
  assert.deepEqual(parseTime("12", true), ["12:00", "00:00"]);
  assert.deepEqual(parseTime("19:15", true), ["19:15"]);
  assert.deepEqual(parseTime("0", true), ["00:00"]);
});

test("a typed time on a 24-hour clock has one reading", () => {
  assert.deepEqual(parseTime("7", false), ["07:00"]);
  assert.deepEqual(parseTime("1915", false), ["19:15"]);
  assert.deepEqual(parseTime("19:15", false), ["19:15"]);
  assert.deepEqual(parseTime("0005", false), ["00:05"]);
});

test("text that is not a time of day has no reading", () => {
  for (const text of ["", "24", "7:60", "13pm", "0am", "7:5", "abc", "12345", "7pm30"]) {
    assert.deepEqual(parseTime(text, true), [], text);
    assert.deepEqual(parseTime(text, false), [], text);
  }
});

test("with nothing typed the list has every half hour, and a time between them in its place", () => {
  const onGrid = values(timeChoices("", "20:00", us.format, true));
  assert.equal(onGrid.length, 48);
  assert.equal(onGrid[0], "00:00");
  assert.equal(onGrid[47], "23:30");

  const offGrid = values(timeChoices("", "19:15", us.format, true));
  assert.equal(offGrid.length, 49);
  assert.deepEqual(offGrid.slice(38, 41), ["19:00", "19:15", "19:30"]);
});

test("typed text puts its readings first, then the half hours that start with it", () => {
  assert.deepEqual(values(timeChoices("8", "20:00", us.format, true)), [
    "08:00",
    "20:00",
    "08:30",
    "20:30",
  ]);
  assert.deepEqual(values(timeChoices("8", "20:00", se.format, false)), ["08:00", "08:30"]);
  assert.deepEqual(values(timeChoices("1", "20:00", se.format, false)).slice(0, 3), [
    "01:00",
    "01:30",
    "10:00",
  ]);
  assert.deepEqual(values(timeChoices("19:47", "20:00", se.format, false)), ["19:47"]);
  assert.deepEqual(values(timeChoices("9:3", "20:00", us.format, true)), ["09:30", "21:30"]);
  assert.deepEqual(values(timeChoices("xyz", "20:00", us.format, true)), []);
});
