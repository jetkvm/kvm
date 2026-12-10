// Pastes are typed by the device one after another, and the info bar's
// Cancel stops the one being typed and drops the ones waiting behind it.
// Runs the real InfoBar, usePaste and useKeyboard over a recorded HID channel.
// Run from ui/: node tests/paste-cancel.mjs
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { rolldown } from "rolldown";
import { chromium } from "playwright";

const src = fileURLToPath(new URL("../src/", import.meta.url));
const entry = fileURLToPath(new URL("./paste-cancel-entry.ts", import.meta.url));
const bundle = await rolldown({
  input: entry,
  transform: { define: { "process.env.NODE_ENV": '"production"' } },
  plugins: [
    {
      name: "paste-cancel-test",
      resolveId(source) {
        if (source === entry) return entry;
        if (["@hooks/stores", "@/hooks/stores", "./stores"].includes(source)) return "\0stores";
        if (source === "@/utils") return "\0utils";
        if (source === "@hooks/useHidRpc" || source === "@/hooks/useHidRpc") return "\0hidrpc";
        if (source === "@/hooks/useJsonRpc") return "\0jsonrpc";
        if (source === "@localizations/messages.js") return "\0messages";
        if (source === "@/notifications") return "\0notifications";
        if (source === "@hooks/useKeyboard") return `${src}hooks/useKeyboard.ts`;
        if (source.startsWith("@/")) {
          const path = `${src}${source.slice(2)}`;
          return path.endsWith(".ts") ? path : `${path}.ts`;
        }
      },
      load(id) {
        if (id === "\0stores")
          return `
        const pick = (state, selector) => (selector ? selector(state) : state);
        export const useHidStore = selector => pick(window.hid, selector);
        export const useRTCStore = selector => pick(window.rtc, selector);
        export const useMouseStore = selector => pick({}, selector);
        export const useMouseMode = () => "absolute";
        export const useSettingsStore = selector => pick({ debugMode: false, showPressedKeys: false }, selector);
        export const useVideoStore = selector => pick({ width: 0, height: 0, clientWidth: 0, clientHeight: 0 }, selector);
        export const useCapability = () => false;
        export const hidKeyBufferSize = 6;
        export const hidErrorRollOver = 1;
      `;
        if (id === "\0notifications")
          return "export default { error: message => window.errors.push(message), success() {} };";
        if (id === "\0utils")
          return "export const sleep = ms => new Promise(r => setTimeout(r, ms));";
        if (id === "\0jsonrpc") return "export const useJsonRpc = () => ({ send() {} });";
        if (id === "\0hidrpc")
          return `
        import { useEffect } from "react";
        export function useHidRpc(listener) {
          useEffect(() => {
            if (!listener) return;
            window.listeners.add(listener);
            return () => window.listeners.delete(listener);
          }, [listener]);
          return {
            rpcHidStatus: "ready",
            rpcHidReady: true,
            reportTypeText: (text, delay, flags, run) => window.sent.push(["text", run, text, delay]) > 0,
            cancelOngoingKeyboardMacro: () => window.sent.push(["cancel"]),
            reportKeyboardMacroEvent: () => true,
            reportKeypressEvent() {},
            reportKeyboardEvent() {},
            reportKeypressKeepAlive() {},
          };
        }
      `;
        if (id === "\0messages")
          return "export const m = new Proxy({}, { get: (_, name) => () => String(name) });";
        if (id === entry)
          return `
        import { createElement } from "react";
        import { createRoot } from "react-dom/client";
        import { flushSync } from "react-dom";
        import InfoBar from "../src/components/InfoBar";
        import usePaste from "../src/hooks/usePaste";
        import { KeyboardMacroStateMessage } from "../src/hooks/hidRpc";
        function Paster() { window.paste = usePaste(); return null; }
        window.mount = () => flushSync(() =>
          createRoot(document.getElementById("root")).render([
            createElement(InfoBar, { key: "bar" }),
            createElement(Paster, { key: "paster" }),
          ]));
        window.emitState = async (state, run) => {
          for (const listener of [...window.listeners]) {
            listener(new KeyboardMacroStateMessage(state, run));
            await Promise.resolve();
          }
        };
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
  await page.setContent('<div id="root"></div>');
  await page.addScriptTag({ content: output[0].code });

  const typing = await page.evaluate(async () => {
    const tick = () => new Promise(r => setTimeout(r, 0));
    window.watch = promise => {
      const seen = { value: "pending" };
      promise.then(
        value => (seen.value = value),
        error => (seen.value = `error: ${error.message}`),
      );
      return seen;
    };
    window.listeners = new Set();
    window.sent = [];
    window.errors = [];
    window.hid = {
      isPasteInProgress: true,
      keysDownState: { modifier: 0, keys: [0, 0, 0, 0, 0, 0] },
      keyboardLedState: {},
      usbState: "configured",
      setPasteModeEnabled() {},
      setKeysDownState() {},
      setKeyboardLedState() {},
    };
    const channel = new EventTarget();
    channel.readyState = "open";
    window.rtc = { rpcHidChannel: channel, rpcDataChannel: channel };
    window.mount();

    window.first = window.watch(window.paste.pasteText("first"));
    window.second = window.watch(window.paste.pasteText("second"));
    await tick();
    const whileFirstTypes = [...window.sent];
    await window.emitState(true, 1);
    await window.emitState(false, 1);
    await tick();
    const afterFirst = [...window.sent];
    await window.emitState(true, 2);
    window.third = window.watch(window.paste.pasteText("third"));
    await tick();
    return { whileFirstTypes, afterFirst, first: window.first.value };
  });
  // The second paste waits for the device to finish the first, and both are
  // typed with the paste popover's default delay between keys.
  assert.deepEqual(typing, {
    whileFirstTypes: [["text", 1, "first", 20]],
    afterFirst: [
      ["text", 1, "first", 20],
      ["text", 2, "second", 20],
    ],
    first: true,
  });

  await page.getByRole("button", { name: "cancel" }).click();
  const cancelled = await page.evaluate(async () => {
    const tick = () => new Promise(r => setTimeout(r, 0));
    const sentOnCancel = [...window.sent];
    await window.emitState(false, 2);
    await tick();
    const fourth = window.watch(window.paste.pasteText("fourth"));
    await tick();
    return {
      sentOnCancel,
      second: window.second.value,
      third: window.third.value,
      fourth: fourth.value,
      sent: window.sent,
      errors: window.errors,
    };
  });
  // Cancel stops the paste being typed; the one waiting is never sent, the
  // stopped one is no failure, and the next paste is sent at once.
  assert.deepEqual(cancelled, {
    sentOnCancel: [["text", 1, "first", 20], ["text", 2, "second", 20], ["cancel"]],
    second: false,
    third: false,
    fourth: "pending",
    sent: [
      ["text", 1, "first", 20],
      ["text", 2, "second", 20],
      ["cancel"],
      ["text", 3, "fourth", 20],
    ],
    errors: [],
  });
  console.log("Paste queue and info bar cancel: one after another, cancel drops the rest: OK");
} finally {
  await browser.close();
}
