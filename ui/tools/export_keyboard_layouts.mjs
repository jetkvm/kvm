#!/usr/bin/env node
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";

import { isTypeable, loadKeyboardLayouts } from "./keyboard_layouts.mjs";

const outFile = process.argv[2];
if (!outFile) {
  console.error("usage: export_keyboard_layouts.mjs <output.json>");
  process.exit(1);
}

const keyInfo = info => ({
  key: String(info.key),
  ...(info.shift && { shift: true }),
  ...(info.altRight && { altRight: true }),
});

const { keyboards } = await loadKeyboardLayouts();
const layouts = {};
for (const layout of keyboards) {
  const chars = {};
  for (const [char, combo] of Object.entries(layout.chars)) {
    if (!isTypeable(char)) continue;
    chars[char.normalize("NFC")] = {
      ...keyInfo(combo),
      ...(combo.deadKey && { deadKey: true }),
      ...(combo.accentKey && { accentKey: keyInfo(combo.accentKey) }),
    };
  }
  layouts[layout.isoCode] = chars;
}

const target = resolve(outFile);
mkdirSync(dirname(target), { recursive: true });
writeFileSync(target, JSON.stringify(layouts));
console.log(`${keyboards.length} keyboard layouts exported to ${target}`);
