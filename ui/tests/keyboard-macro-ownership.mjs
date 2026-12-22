import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";

import { chromium } from "playwright";
import { rolldown } from "rolldown";

const entry = fileURLToPath(new URL("./keyboard-macro-entry.ts", import.meta.url));
const bundle = await rolldown({
  input: entry,
  transform: { define: { "process.env.NODE_ENV": '"production"' } },
  plugins: [
    {
      name: "keyboard-test-transport",
      resolveId(source) {
        if (source === entry) return entry;
        if (source === "@/hooks/useHidRpc")
          return fileURLToPath(new URL("../src/hooks/useHidRpc.ts", import.meta.url));
        if (["@hooks/stores", "@/hooks/stores", "./stores"].includes(source)) return "\0stores";
        if (source === "@/hooks/useJsonRpc") return "\0jsonrpc";
        if (source === "@/keyboardMappings") return "\0mappings";
        if (source === "@/utils") return "\0utils";
        if (source === "@/notifications") return "\0notifications";
        if (source === "@localizations/messages.js") return "\0messages";
        if (source === "@/hooks/hidRpc")
          return fileURLToPath(new URL("../src/hooks/hidRpc.ts", import.meta.url));
      },
      load(id) {
        if (id === "\0stores")
          return `
        const pick = (state, selector) => (selector ? selector(state) : state);
        const hid = {
          setPasteModeEnabled(enabled) { window.pasteModes.push(enabled); },
          setKeysDownState({keys}) { window.replies.push(keys[0]); },
          setKeyboardLedState({caps_lock}) { window.replies.push(caps_lock); },
        };
        export const useRTCStore = selector => pick(window.store, selector);
        export const useHidStore = selector => pick(hid, selector);
        useHidStore.getState = () => hid;
        export const hidKeyBufferSize = 6;
        export const hidErrorRollOver = 1;
      `;
        if (id === "\0jsonrpc") return "export const useJsonRpc = () => ({send() {}});";
        if (id === "\0mappings")
          return "export const keys = {KeyA:4,KeyB:5,KeyC:6,KeyD:7,KeyE:8,KeyF:9,KeyG:10}, modifiers = {}, hidKeyToModifierMask = {};";
        if (id === "\0notifications")
          return "export default { error: message => window.errors.push(message) };";
        if (id === "\0messages")
          return "export const m = { macro_step_too_many_keys: ({ max }) => `more than ${max} keys` };";
        if (id === "\0utils")
          return "export const sleep = ms => new Promise(r => setTimeout(r, ms));";
        if (id === entry)
          return `
        import {createElement} from 'react';
        import {createRoot} from 'react-dom/client';
        import {flushSync} from 'react-dom';
        import useKeyboard, {handleKeyboardMessage} from '../src/hooks/useKeyboard';
        import {useHidRpc} from '@/hooks/useHidRpc';
        import {HID_RPC_MESSAGE_TYPES} from '../src/hooks/hidRpc';
        window.types = HID_RPC_MESSAGE_TYPES;
        const root = createRoot(document.getElementById('root'));
        function Device() { useHidRpc(handleKeyboardMessage); return null; }
        function Hook({id}) { window.apis[id] = useKeyboard(); return null; }
        window.renderHooks = generation => flushSync(() => root.render([
          createElement(Device, {key:'device'}),
          createElement(Hook, {id:0, key:'popover'+generation}),
          createElement(Hook, {id:1, key:'toolbar'}),
        ]));
        window.emitState = (state, run) => window.store.rpcHidChannel.receive(
          HID_RPC_MESSAGE_TYPES.KeyboardMacroState, Number(state), run,
        );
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
  await page.setContent('<div id="root"></div>');
  await page.addScriptTag({ content: output[0].code });
  const result = await page.evaluate(async () => {
    class Channel extends EventTarget {
      readyState = "open";
      receive(...bytes) {
        this.dispatchEvent(new MessageEvent("message", { data: new Uint8Array(bytes).buffer }));
      }
      send(bytes) {
        const [type, first, second] = bytes;
        if (type === window.types.KeyboardMacroReport) {
          window.sent.push(["macro", first, new DataView(bytes.buffer).getUint32(2)]);
        } else if (type === window.types.TypeText) {
          window.sent.push(["text", second, first, bytes.length - 5]);
        } else if (type === window.types.CancelKeyboardMacroReport) {
          window.cancels++;
        }
      }
      close() {
        this.readyState = "closed";
        this.dispatchEvent(new Event("close"));
      }
    }
    window.replies = [];
    window.apis = [];
    window.sent = [];
    window.cancels = 0;
    window.pasteModes = [];
    window.errors = [];
    window.store = { rpcHidChannel: new Channel(), rpcHidProtocolVersion: 1 };
    window.renderHooks(0);
    window.store.rpcHidChannel.receive(window.types.KeysDownState, 0, 4, 0, 0, 0, 0, 0);
    const tick = () => new Promise(r => setTimeout(r, 0));
    const watch = promise => {
      let outcome = "pending";
      promise.then(
        value => {
          outcome = value ?? "done";
        },
        () => {
          outcome = "rejected";
        },
      );
      return () => outcome;
    };
    const keyB = [{ keys: ["KeyB"], modifiers: [], delay: 1 }];

    const sevenKeys = await window.apis[1].executeMacro([
      { keys: ["KeyA", "KeyB", "KeyC", "KeyD", "KeyE", "KeyF", "KeyG"], modifiers: [], delay: 1 },
    ]);
    const sixKeysAndAnUnknownName = await window.apis[1].executeMacro([
      {
        keys: ["KeyA", "KeyB", "KeyC", "KeyD", "KeyE", "KeyF", "NoSuchKey"],
        modifiers: [],
        delay: 1,
      },
    ]);
    const errorsAfterSevenKeys = [...window.errors];

    const paste = watch(window.apis[0].pasteText("a".repeat(1030), 1));
    const cancelsAfterPasteStart = window.cancels;
    const macro = watch(window.apis[1].executeMacro(keyB));
    const cancelsAfterMacroStart = window.cancels;
    await window.emitState(true, 1);
    await window.emitState(false, 1);
    await tick();
    const afterPasteStop = { paste: paste(), macro: macro() };
    await window.emitState(true, 2);
    await window.emitState(false, 2);
    await tick();
    const afterMacroStop = macro();

    const remounted = watch(window.apis[0].pasteText("abc", 1));
    const cancelsAfterIdleStart = window.cancels;
    window.renderHooks(1);
    window.store.rpcHidChannel.receive(window.types.KeyboardLedState, 2);
    await window.apis[1].cancelExecuteMacro();
    await window.emitState(false, 3);
    await tick();
    const afterRemountedStop = remounted();

    const dropped = watch(window.apis[1].executeMacro(keyB));
    await window.emitState(false, 4);
    await tick();
    const afterDroppedStop = dropped();

    const closed = watch(window.apis[1].executeMacro(keyB));
    const previous = window.store.rpcHidChannel;
    previous.close();
    await tick();

    window.store.rpcHidChannel = new Channel();
    window.renderHooks(2);
    previous.receive(window.types.KeysDownState, 0, 5, 0, 0, 0, 0, 0);
    window.store.rpcHidChannel.receive(window.types.KeysDownState, 0, 6, 0, 0, 0, 0, 0);
    return {
      sevenKeys,
      sixKeysAndAnUnknownName,
      errorsAfterSevenKeys,
      sent: window.sent,
      replies: window.replies,
      afterPasteStop,
      afterMacroStop,
      afterRemountedStop,
      afterDroppedStop,
      cancelsAfterPasteStart,
      cancelsAfterMacroStart,
      cancelsAfterIdleStart,
      cancels: window.cancels,
      afterClose: closed(),
      pasteModes: window.pasteModes,
    };
  });
  assert.deepEqual(result, {
    sevenKeys: false,
    sixKeysAndAnUnknownName: false,
    errorsAfterSevenKeys: ["more than 6 keys", "more than 6 keys"],
    replies: [4, true, 6],
    sent: [
      ["text", 1, 3, 512],
      ["text", 1, 1, 512],
      ["text", 1, 5, 6],
      ["macro", 2, 2],
      ["text", 3, 7, 3],
      ["macro", 4, 2],
      ["macro", 5, 2],
    ],
    afterPasteStop: { paste: "done", macro: "pending" },
    afterMacroStop: true,
    afterRemountedStop: "rejected",
    afterDroppedStop: false,
    cancelsAfterPasteStart: 0,
    cancelsAfterMacroStart: 1,
    cancelsAfterIdleStart: 1,
    cancels: 2,
    afterClose: false,
    pasteModes: [true, false, false, false],
  });
  console.log(
    "Keyboard runs: a step with more key names than one report holds fails with a message and sends nothing, all pieces at once, each run waits for its own stop, a stop without a start fails, only a paste sets paste mode, a start cancels only while a run is active, remount, cancel, close: OK",
  );
} finally {
  await browser.close();
}
