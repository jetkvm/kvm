import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";

import { chromium } from "playwright";
import { rolldown } from "rolldown";

const src = fileURLToPath(new URL("../src/", import.meta.url));
const entry = "\0entry";
const bundle = await rolldown({
  input: entry,
  transform: { define: { "process.env.NODE_ENV": '"production"' } },
  plugins: [
    {
      name: "type-by-character-env",
      resolveId(source) {
        if (source === entry) return entry;
        if (source === "@hooks/useTextCapture") return `${src}hooks/useTextCapture.ts`;
        if (source === "@hooks/useTypeByCharacter") return `${src}hooks/useTypeByCharacter.ts`;
        if (source.startsWith("@/")) return `${src}${source.slice(2)}.ts`;
      },
      load(id) {
        if (id !== entry) return;
        return `
          import { createElement, useEffect, useState } from "react";
          import { createRoot } from "react-dom/client";
          import { flushSync } from "react-dom";
          import { keys } from "@/keyboardMappings";
          import useTypeByCharacter from "@hooks/useTypeByCharacter";

          const layout = {
            keys: { KeyA: [], KeyC: [], KeyY: [], KeyZ: [], Digit1: [], Digit7: [], Slash: [] },
            chars: {
              " ": [{ key: "Space" }],
              "/": [{ key: "Slash" }],
              "1": [{ key: "Digit1" }],
              B: [{ key: "KeyB", modifiers: ["ShiftLeft"] }],
              "é": [{ key: "Quote" }, { key: "KeyE" }],
              "´": [{ key: "Quote" }, { key: "Space" }],
              a: [{ key: "KeyA" }],
              c: [{ key: "KeyC" }],
              z: [{ key: "KeyZ" }],
            },
          };
          const typeText = async text => window.sent.push(["text", text]);
          const handleKeyPress = (key, press) => window.sent.push([key, press]);

          function Video({ field, macClient }) {
            const typing = useTypeByCharacter({
              field,
              macClient,
              layout,
              typeText,
              handleKeyPress,
            });
            useEffect(() => {
              const down = e => {
                const hidKey = typing.hidKey(e, e.code, true);
                if (typing.keyDown(e)) return;
                e.preventDefault();
                if (hidKey === undefined || typing.beforePress(hidKey)) return;
                handleKeyPress(hidKey, true);
              };
              const up = e => {
                const hidKey = typing.hidKey(e, e.code, false);
                if (typing.keyUp(e, hidKey)) return;
                e.preventDefault();
                if (hidKey !== undefined) handleKeyPress(hidKey, false);
              };
              document.addEventListener("keydown", down);
              document.addEventListener("keyup", up);
              return () => {
                document.removeEventListener("keydown", down);
                document.removeEventListener("keyup", up);
              };
            }, [typing]);
            return typing.skipped && createElement("p", { id: "skipped" }, typing.skipped);
          }

          function Page() {
            const [field, setField] = useState(null);
            const [second, setSecond] = useState(null);
            const [attached, setAttached] = useState(true);
            const [useSecond, setUseSecond] = useState(false);
            const [macClient, setMacClient] = useState(false);
            window.macClient = on => flushSync(() => setMacClient(on));
            window.attach = on => flushSync(() => setAttached(on));
            window.useSecond = on => flushSync(() => setUseSecond(on));
            return createElement(
              "div",
              null,
              createElement("textarea", { ref: setField }),
              createElement("textarea", { ref: setSecond }),
              createElement(Video, {
                field: attached ? (useSecond ? second : field) : null,
                macClient,
              }),
            );
          }

          window.mount = () => {
            const root = createRoot(document.getElementById("root"));
            flushSync(() => root.render(createElement(Page)));
          };
        `;
      },
    },
  ],
});
const { output } = await bundle.generate({ format: "iife" });
await bundle.close();

const shift = 8;
const ctrl = 2;

const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN, headless: true });
try {
  const page = await browser.newPage();
  page.on("pageerror", error => console.error(error));
  await page.setContent('<button id="video">video</button><div id="root"></div>');
  await page.addScriptTag({ content: output[0].code });
  await page.evaluate(() => {
    document.getElementById("video").addEventListener("keydown", e => {
      if (e.code === "Space") e.preventDefault();
    });
    window.mount();
  });
  const cdp = await page.context().newCDPSession(page);

  const key = (type, code, key, modifiers = 0, text, autoRepeat = false) =>
    cdp.send("Input.dispatchKeyEvent", {
      type: type === "down" ? (text ? "keyDown" : "rawKeyDown") : "keyUp",
      code,
      key,
      modifiers,
      autoRepeat,
      ...(text ? { text, unmodifiedText: text } : {}),
    });

  async function run(name, steps, expected) {
    await page.evaluate(() => {
      window.sent = [];
      document.getElementById("video").focus();
    });
    for (const step of steps) await step();
    await page.waitForTimeout(50);
    assert.deepEqual(await page.evaluate(() => window.sent), expected, name);
  }

  const S = 0xe1;
  const C = 0xe0;
  await run(
    "Shift+7 on a Spanish keyboard types / without Shift",
    [
      () => key("down", "ShiftLeft", "Shift", shift),
      () => key("down", "Digit7", "/", shift, "/"),
      () => key("up", "Digit7", "/", shift),
      () => key("up", "ShiftLeft", "Shift"),
    ],
    [["text", "/"]],
  );

  await run(
    "Shift+Left selects, then Shift+B types B with Shift released",
    [
      () => key("down", "ShiftLeft", "Shift", shift),
      () => key("down", "ArrowLeft", "ArrowLeft", shift),
      () => key("up", "ArrowLeft", "ArrowLeft", shift),
      () => key("down", "KeyB", "B", shift, "B"),
      () => key("up", "KeyB", "B", shift),
      () => key("up", "ShiftLeft", "Shift"),
    ],
    [
      [S, true],
      [0x50, true],
      [0x50, false],
      [S, false],
      ["text", "B"],
    ],
  );

  await run(
    "Ctrl+Z on a German keyboard presses the Z key of the target layout",
    [
      () => key("down", "ControlLeft", "Control", ctrl),
      () => key("down", "KeyY", "z", ctrl),
      () => key("up", "KeyY", "z", ctrl),
      () => key("up", "ControlLeft", "Control"),
    ],
    [
      [C, true],
      [0x1d, true],
      [0x1d, false],
      [C, false],
    ],
  );

  await run(
    "a shortcut key releases the key it pressed when Ctrl goes up first",
    [
      () => key("down", "ControlLeft", "Control", ctrl),
      () => key("down", "KeyY", "z", ctrl),
      () => key("up", "ControlLeft", "Control"),
      () => key("up", "KeyY", "z"),
    ],
    [
      [C, true],
      [0x1d, true],
      [C, false],
      [0x1d, false],
    ],
  );

  await run(
    "a shortcut key held after Ctrl goes up is released before it repeats as text",
    [
      () => key("down", "ControlLeft", "Control", ctrl),
      () => key("down", "KeyY", "z", ctrl),
      () => key("up", "ControlLeft", "Control"),
      () => key("down", "KeyY", "z", 0, "z", true),
      () => key("up", "KeyY", "z"),
    ],
    [
      [C, true],
      [0x1d, true],
      [C, false],
      [0x1d, false],
      ["text", "z"],
    ],
  );

  await run(
    "a shortcut key on the same position is also released before it repeats as text",
    [
      () => key("down", "ControlLeft", "Control", ctrl),
      () => key("down", "KeyC", "c", ctrl),
      () => key("up", "ControlLeft", "Control"),
      () => key("down", "KeyC", "c", 0, "c", true),
      () => key("up", "KeyC", "c"),
    ],
    [
      [C, true],
      [0x06, true],
      [C, false],
      [0x06, false],
      ["text", "c"],
    ],
  );

  await run(
    "Ctrl+Shift+Z keeps Shift and presses the Z key of the target layout",
    [
      () => key("down", "ControlLeft", "Control", ctrl),
      () => key("down", "ShiftLeft", "Shift", ctrl | shift),
      () => key("down", "KeyY", "Z", ctrl | shift),
      () => key("up", "KeyY", "Z", ctrl | shift),
      () => key("up", "ShiftLeft", "Shift", ctrl),
      () => key("up", "ControlLeft", "Control"),
    ],
    [
      [C, true],
      [S, true],
      [0x1d, true],
      [0x1d, false],
      [S, false],
      [C, false],
    ],
  );

  await run(
    "Ctrl+Shift+7 on a Spanish keyboard goes by position, because the target types / without Shift",
    [
      () => key("down", "ControlLeft", "Control", ctrl),
      () => key("down", "ShiftLeft", "Shift", ctrl | shift),
      () => key("down", "Digit7", "/", ctrl | shift),
      () => key("up", "Digit7", "/", ctrl | shift),
      () => key("up", "ShiftLeft", "Shift", ctrl),
      () => key("up", "ControlLeft", "Control"),
    ],
    [
      [C, true],
      [S, true],
      [0x24, true],
      [0x24, false],
      [S, false],
      [C, false],
    ],
  );

  await run(
    "Ctrl+1 on the numeric keypad stays on the numeric keypad",
    [
      () => key("down", "ControlLeft", "Control", ctrl),
      () => key("down", "Numpad1", "1", ctrl),
      () => key("up", "Numpad1", "1", ctrl),
      () => key("up", "ControlLeft", "Control"),
    ],
    [
      [C, true],
      [0x59, true],
      [0x59, false],
      [C, false],
    ],
  );

  await run(
    "Ctrl+C on the same key presses that key",
    [
      () => key("down", "ControlLeft", "Control", ctrl),
      () => key("down", "KeyC", "c", ctrl),
      () => key("up", "KeyC", "c", ctrl),
      () => key("up", "ControlLeft", "Control"),
    ],
    [
      [C, true],
      [0x06, true],
      [0x06, false],
      [C, false],
    ],
  );

  await run(
    "a dead key and e type é once",
    [
      () => key("down", "BracketLeft", "Dead"),
      () => cdp.send("Input.imeSetComposition", { text: "´", selectionStart: 1, selectionEnd: 1 }),
      () => key("up", "BracketLeft", "Dead"),
      () => key("down", "KeyE", "Process"),
      () => cdp.send("Input.insertText", { text: "é" }),
      () => key("up", "KeyE", "e"),
    ],
    [["text", "é"]],
  );

  await run(
    "a character that the browser reports after the key event is typed once",
    [
      () => key("down", "KeyY", "z"),
      () => page.waitForTimeout(30),
      () => cdp.send("Input.insertText", { text: "z" }),
      () => key("up", "KeyY", "z"),
    ],
    [["text", "z"]],
  );

  await run(
    "a held key that the browser does not repeat as text sends nothing more",
    [
      () => key("down", "KeyY", "z", 0, "z"),
      () => key("down", "KeyY", "z", 0, undefined, true),
      () => page.waitForTimeout(30),
      () => key("down", "KeyY", "z", 0, undefined, true),
      () => page.waitForTimeout(30),
      () => key("up", "KeyY", "z"),
    ],
    [["text", "z"]],
  );

  await run(
    "Space is typed when the video element has focus and cancels the key",
    [() => key("down", "Space", " ", 0, " "), () => key("up", "Space", " ")],
    [["text", " "]],
  );

  await run(
    "a character the layout cannot type is skipped",
    [() => key("down", "KeyE", "€", 0, "€"), () => key("up", "KeyE", "€")],
    [],
  );
  assert.equal(await page.textContent("#skipped"), "€", "the skipped character is shown");

  await run(
    "Caps Lock stays on this computer",
    [() => key("down", "CapsLock", "CapsLock"), () => key("up", "CapsLock", "CapsLock")],
    [],
  );

  await run(
    "a text key held into a Ctrl shortcut is released by position",
    [
      () => key("down", "KeyA", "a", 0, "a"),
      () => key("down", "ControlLeft", "Control", ctrl),
      () => key("down", "KeyA", "a", ctrl),
      () => key("up", "KeyA", "a", ctrl),
      () => key("up", "ControlLeft", "Control"),
    ],
    [
      ["text", "a"],
      [C, true],
      [0x04, true],
      [0x04, false],
      [C, false],
    ],
  );

  await run(
    "a Shift held while the text field changes to another one still selects",
    [
      () => key("down", "ShiftLeft", "Shift", shift),
      () => page.evaluate(() => window.useSecond(true)),
      () => key("down", "ArrowLeft", "ArrowLeft", shift),
      () => key("up", "ArrowLeft", "ArrowLeft", shift),
      () => key("up", "ShiftLeft", "Shift"),
      () => key("down", "KeyY", "z", 0, "z"),
      () => key("up", "KeyY", "z"),
      () => page.evaluate(() => window.useSecond(false)),
    ],
    [
      [S, true],
      [0x50, true],
      [0x50, false],
      [S, false],
      ["text", "z"],
    ],
  );

  await run(
    "a Shift that is still held after the window lost focus is pressed for the next key",
    [
      () => key("down", "ShiftLeft", "Shift", shift),
      () => page.evaluate(() => window.dispatchEvent(new Event("blur"))),
      () => key("down", "ArrowLeft", "ArrowLeft", shift),
      () => key("up", "ArrowLeft", "ArrowLeft", shift),
      () => key("up", "ShiftLeft", "Shift"),
      () => key("down", "ArrowLeft", "ArrowLeft"),
      () => key("up", "ArrowLeft", "ArrowLeft"),
    ],
    [
      [S, true],
      [0x50, true],
      [0x50, false],
      [S, false],
      [0x50, true],
      [0x50, false],
    ],
  );

  await run(
    "a Shift that the page saw only on another key is released when the other Shift key goes up",
    [
      () => key("down", "ArrowLeft", "ArrowLeft", shift),
      () => key("up", "ArrowLeft", "ArrowLeft", shift),
      () => key("up", "ShiftRight", "Shift"),
    ],
    [
      [S, true],
      [0x50, true],
      [0x50, false],
      [S, false],
      [0xe5, false],
    ],
  );

  await page.evaluate(() => window.macClient(true));
  await run(
    "on a Mac, a held key does not type again when the text field changes",
    [
      () => key("down", "KeyY", "z", 0, "z"),
      () => page.evaluate(() => window.useSecond(true)),
      () => key("down", "KeyY", "z", 0, "z", true),
      () => key("down", "KeyY", "z", 0, "z", true),
      () => key("up", "KeyY", "z"),
      () => key("down", "KeyY", "z", 0, "z"),
      () => key("up", "KeyY", "z"),
      () => page.evaluate(() => window.useSecond(false)),
    ],
    [
      ["text", "z"],
      ["text", "z"],
    ],
  );
  await page.evaluate(() => window.macClient(false));

  await run(
    "a Shift held while the field goes away is not pressed later",
    [
      () => key("down", "ShiftLeft", "Shift", shift),
      () => page.evaluate(() => window.attach(false)),
      () => key("up", "ShiftLeft", "Shift"),
      () => page.evaluate(() => window.attach(true)),
      () => key("down", "ArrowLeft", "ArrowLeft"),
      () => key("up", "ArrowLeft", "ArrowLeft"),
    ],
    [
      [S, false],
      [0x50, true],
      [0x50, false],
    ],
  );

  await run(
    "a composition that ends while the field is away does not block later text",
    [
      () => key("down", "BracketLeft", "Dead"),
      () => cdp.send("Input.imeSetComposition", { text: "´", selectionStart: 1, selectionEnd: 1 }),
      () => key("up", "BracketLeft", "Dead"),
      () => page.evaluate(() => window.attach(false)),
      () => cdp.send("Input.insertText", { text: "é" }),
      () => page.evaluate(() => window.attach(true)),
      () => key("down", "KeyA", "a", 0, "a"),
      () => key("up", "KeyA", "a"),
    ],
    [["text", "a"]],
  );

  console.log("Type by character: layout differences, selection, shortcuts, dead keys: OK");
} finally {
  await browser.close();
}
