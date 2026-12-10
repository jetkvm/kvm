// The hidden text input hands on what a dictation tool or an IME inserts:
// only what was added, IME text once committed, and a value a tool replaced
// as a whole. The text stays in the field for a moment so a dictation tool
// can read it back, then the field is cleared.
// Runs the real TargetTextInput in a browser.
// Run from ui/: node tests/target-text-input.mjs
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { rolldown } from "rolldown";
import { chromium } from "playwright";

const src = fileURLToPath(new URL("../src/", import.meta.url));
const entry = fileURLToPath(new URL("./target-text-input-entry.ts", import.meta.url));
const bundle = await rolldown({
  input: entry,
  transform: { define: { "process.env.NODE_ENV": '"production"' } },
  plugins: [
    {
      name: "target-text-input-test",
      resolveId(source) {
        if (source === entry) return entry;
        if (source === "@localizations/messages.js") return "\0messages";
        if (source.startsWith("@/")) return `${src}${source.slice(2)}.ts`;
      },
      load(id) {
        if (id === "\0messages")
          return "export const m = { video_text_input_label: () => 'Text input for the target' };";
        if (id === entry)
          return `
        import { createElement } from "react";
        import { createRoot } from "react-dom/client";
        import { flushSync } from "react-dom";
        import TargetTextInput from "../src/components/TargetTextInput";
        window.mount = () => flushSync(() =>
          createRoot(document.getElementById("root")).render(
            createElement(TargetTextInput, { onText: text => window.texts.push(text) })));
      `;
      },
    },
  ],
});
const { output } = await bundle.generate({ format: "iife" });
await bundle.close();

const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN, headless: true });
try {
  const page = await browser.newPage();
  page.on("pageerror", error => console.error(error));
  await page.clock.install();
  await page.setContent('<div id="root"></div>');
  await page.addScriptTag({ content: output[0].code });
  await page.evaluate(() => {
    window.texts = [];
    window.mount();
    const field = document.getElementById("targetTextInput");
    window.insert = (value, isComposing = false) => {
      field.value = value;
      field.dispatchEvent(new InputEvent("input", { bubbles: true, isComposing }));
    };
    window.commit = data =>
      field.dispatchEvent(new CompositionEvent("compositionend", { bubbles: true, data }));
  });
  const field = page.getByRole("textbox", { name: "Text input for the target" });
  assert.equal(await field.getAttribute("tabindex"), "-1", "focusable, never by Tab");

  const taken = await page.evaluate(() => {
    window.insert("Hello");
    window.insert("Hello world");
    window.insert("Hello world今", true);
    const whileComposing = [...window.texts];
    window.commit("今");
    window.insert("Replaced");
    return { whileComposing, texts: [...window.texts] };
  });
  assert.deepEqual(taken, {
    whileComposing: ["Hello", " world"],
    texts: ["Hello", " world", "今", "Replaced"],
  });

  await page.clock.runFor(2500);
  assert.equal(await field.inputValue(), "Replaced", "kept for a dictation tool to read back");
  await page.clock.runFor(1000);
  assert.equal(await field.inputValue(), "", "cleared after a moment");
  await page.evaluate(() => window.insert("Next"));
  assert.deepEqual(await page.evaluate(() => window.texts.at(-1)), "Next");

  console.log("Hidden text input: added text, IME commits, replaced values, kept then cleared: OK");
} finally {
  await browser.close();
}
