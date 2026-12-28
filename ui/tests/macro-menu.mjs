import assert from "node:assert/strict";
import { statSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { chromium } from "playwright";
import { rolldown } from "rolldown";

const src = fileURLToPath(new URL("../src/", import.meta.url));
const entry = fileURLToPath(new URL("./macro-menu-entry.ts", import.meta.url));
const aliases = {
  "@components/": "components/",
  "@hooks/": "hooks/",
  "@routes/": "routes/",
  "@/": "",
};
const mocks = {
  "@hooks/stores": "\0stores",
  "@/hooks/stores": "\0stores",
  "@hooks/useAppNavigation": "\0nav",
  "@hooks/useKeyboard": "\0keyboard",
  "@hooks/useJsonRpc": "\0jsonrpc",
  "@/hooks/useJsonRpc": "\0jsonrpc",
  "@hooks/useKeyboardLayout": "\0layout",
  "@localizations/messages.js": "\0messages",
  "@/notifications": "\0notifications",
};

const bundle = await rolldown({
  input: entry,
  checks: { moduleLevelDirective: false },
  transform: {
    define: {
      "process.env.NODE_ENV": '"production"',
      "import.meta.env": '{ "MODE": "device" }',
      "import.meta.hot": "undefined",
    },
  },
  plugins: [
    {
      name: "macro-menu-test-env",
      resolveId(source) {
        if (source === entry) return entry;
        if (mocks[source]) return mocks[source];
        const prefix = Object.keys(aliases).find(alias => source.startsWith(alias));
        if (!prefix) return;
        const base = `${src}${aliases[prefix]}${source.slice(prefix.length)}`;
        return ["", ".tsx", ".ts", "/index.tsx", "/index.ts"]
          .map(ext => base + ext)
          .find(path => statSync(path, { throwIfNoEntry: false })?.isFile());
      },
      load(id) {
        if (id === "\0stores")
          return `
        const pick = (state, selector) => (selector ? selector(state) : state);
        export const useHidStore = selector => pick(window.hid, selector);
        export const useMacrosStore = selector => pick(window.macroStore, selector);
        export const generateMacroId = () => "new-id";
      `;
        if (id === "\0nav")
          return "export const useDeviceUiNavigation = () => ({ navigateTo: path => window.navigated.push(path) });";
        if (id === "\0keyboard")
          return "export default () => ({ executeMacro: steps => window.ran.push(steps) });";
        if (id === "\0jsonrpc") return "export const useJsonRpc = () => ({ send() {} });";
        if (id === "\0layout") return "export default () => null;";
        if (id === "\0notifications") return "export default { success() {}, error() {} };";
        if (id === "\0messages")
          return "export const m = new Proxy({}, { get: (_, name) => () => String(name) });";
        if (id === entry)
          return `
        import { createElement } from "react";
        import { createRoot } from "react-dom/client";
        import { flushSync } from "react-dom";
        import { createMemoryRouter, RouterProvider } from "react-router";
        import PhoneKeyboard from "../src/components/VirtualKeyboardPhone";
        import MacroBar from "../src/components/MacroBar";
        import SettingsMacrosRoute from "../src/routes/devices.$id.settings.macros";
        const views = {
          phone: () => createElement(PhoneKeyboard, {
            layout: null,
            downKeys: new Set(),
            handleKeyPress: (key, press) => window.pressed.push([key, press]),
            executeMacro: steps => window.ran.push(steps),
            typeText() {},
          }),
          bar: () => createElement(MacroBar),
          settings: () => createElement(SettingsMacrosRoute),
        };
        let root = null;
        window.mount = view => {
          root = createRoot(document.getElementById("root"));
          const router = createMemoryRouter([{ path: "*", element: views[view]() }]);
          flushSync(() => root.render(createElement(RouterProvider, { router })));
        };
        window.unmount = () => flushSync(() => root.unmount());
      `;
      },
    },
  ],
});
const { output } = await bundle.generate({ format: "iife" });
await bundle.close();

const step = (keys, modifiers) => ({ keys, modifiers, delay: 50 });
const lock = { id: "lock", name: "Lock", steps: [step(["KeyL"], ["MetaLeft"])], sortOrder: 1 };
const cad = {
  id: "cad",
  name: "Reboot",
  steps: [step(["Delete"], ["AltLeft", "ControlLeft"])],
  sortOrder: 2,
};

const manyMacros = Array.from({ length: 9 }, (_, index) => ({ ...lock, id: `m${index}` }));

const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN, headless: true });
try {
  const page = await browser.newPage({ viewport: { width: 390, height: 700 }, hasTouch: true });
  page.on("pageerror", error => console.error(error));
  await page.setContent('<div id="root"></div>');
  await page.addScriptTag({ content: output[0].code });

  async function mount(view, { macros, keyboardOpen = true, initialized = true }) {
    await page.evaluate(
      ({ view, macros, keyboardOpen, initialized }) => {
        window.ran = [];
        window.pressed = [];
        window.navigated = [];
        window.saved = [];
        window.keyboardToggles = [];
        window.hid = {
          isVirtualKeyboardEnabled: keyboardOpen,
          setVirtualKeyboardEnabled: open => window.keyboardToggles.push(open),
        };
        window.macroStore = {
          macros,
          initialized,
          loading: false,
          loadMacros() {},
          setSendFn() {},
          saveMacros: async list => void window.saved.push(list),
        };
        window.mount(view);
      },
      { view, macros, keyboardOpen, initialized },
    );
  }
  const unmount = () => page.evaluate(() => window.unmount());
  const state = () => page.evaluate(() => ({ ran: window.ran, navigated: window.navigated }));

  await mount("phone", { macros: [lock, cad] });
  const keyboard = page.getByTestId("virtual-keyboard-phone");
  assert.equal(
    await keyboard.getByRole("button", { name: "Lock" }).count(),
    0,
    "phone: macros are not in the key row",
  );
  await keyboard.getByRole("button", { name: "macros_title" }).click();
  const menu = page.getByRole("menu");
  assert.deepEqual(await menu.getByRole("menuitem").allTextContents(), ["Lock", "Reboot"]);
  await menu.getByRole("menuitem", { name: "Reboot" }).click();
  assert.deepEqual(await state(), { ran: [cad.steps], navigated: [] }, "phone: menu runs a macro");
  assert.equal(await menu.count(), 0, "phone: menu closes after a macro runs");

  await keyboard.getByRole("button", { name: "macros_title" }).click();
  await keyboard.getByRole("button", { name: "Esc" }).tap();
  await page.waitForTimeout(200);
  assert.equal(await menu.count(), 0, "phone: a tap outside closes the menu");
  assert.deepEqual(
    await page.evaluate(() => window.pressed),
    [],
    "phone: the tap that closes the menu presses no key",
  );
  await unmount();

  await mount("phone", { macros: manyMacros });
  await page.evaluate(() => (document.getElementById("root").style.paddingTop = "100px"));
  await keyboard.getByRole("button", { name: "macros_title" }).click();
  const barTop = await keyboard.evaluate(element => element.getBoundingClientRect().top);
  assert.equal(
    await menu.evaluate(element => element.style.maxHeight),
    `${barTop - 8}px`,
    "phone: the menu is no taller than the space above the key bar",
  );
  await page.evaluate(() => (document.getElementById("root").style.paddingTop = ""));
  await unmount();

  await mount("phone", { macros: [] });
  await keyboard.getByRole("button", { name: "macros_title" }).click();
  await menu.getByRole("menuitem", { name: "macros_add_new_macro" }).click();
  assert.deepEqual(await state(), { ran: [], navigated: ["/settings/macros"] });
  assert.deepEqual(
    await page.evaluate(() => window.keyboardToggles),
    [false],
    "phone: new macro closes the keyboard",
  );
  await unmount();

  await mount("bar", { macros: [lock] });
  assert.equal(await page.getByRole("button", { name: "Lock" }).count(), 0, "bar: none on phones");
  await unmount();

  await page.setViewportSize({ width: 1280, height: 720 });
  for (const keyboardOpen of [false, true]) {
    await mount("bar", { macros: [lock], keyboardOpen });
    await page.getByRole("button", { name: "Lock" }).click({ force: true, timeout: 1000 });
    assert.deepEqual(
      (await state()).ran,
      keyboardOpen ? [] : [lock.steps],
      `bar: a click ${keyboardOpen ? "does nothing" : "runs the macro"} with the keyboard ${keyboardOpen ? "open" : "closed"}`,
    );
    await unmount();
  }

  await mount("bar", { macros: [lock], keyboardOpen: false });
  await page.evaluate(() => {
    window.forwarded = [];
    document.addEventListener("keydown", event => window.forwarded.push(event.key));
  });
  await page.getByRole("button", { name: "Lock" }).press("Enter");
  assert.deepEqual(
    await page.evaluate(() => ({ forwarded: window.forwarded, ran: window.ran.length })),
    { forwarded: [], ran: 1 },
    "bar: Enter on a macro runs it and does not reach the document key handler",
  );
  await unmount();

  await mount("bar", { macros: [lock], keyboardOpen: false });
  await page.evaluate(() => (window.forwarded = []));
  await page.getByRole("button", { name: "Lock" }).click();
  await page.keyboard.press("Enter");
  assert.deepEqual(
    await page.evaluate(() => ({ forwarded: window.forwarded, ran: window.ran.length })),
    { forwarded: ["Enter"], ran: 1 },
    "bar: Enter after a mouse click on a macro reaches the document key handler and runs nothing",
  );
  await unmount();

  await mount("settings", { macros: [lock, cad] });
  const presets = page.getByRole("button", { name: /^(Ctrl|Alt|Win)\+/ });
  assert.deepEqual(
    await presets.allTextContents(),
    ["Alt+Tab", "Alt+F4", "Ctrl+Alt+Backspace"],
    "settings: presets that match an existing macro are hidden",
  );
  await page.getByRole("button", { name: "Alt+Tab" }).click();
  await page.waitForFunction(() => window.saved.length === 1);
  const [saved] = await page.evaluate(() => window.saved);
  assert.deepEqual(
    saved.map(({ name, steps }) => ({ name, steps })),
    [
      { name: "Lock", steps: lock.steps },
      { name: "Reboot", steps: cad.steps },
      { name: "Alt+Tab", steps: [step(["Tab"], ["AltLeft"])] },
    ],
    "settings: a preset adds one macro at the end",
  );
  await unmount();

  const modifierOnly = {
    id: "shift",
    name: "Shift",
    steps: [step(null, ["ShiftLeft"])],
    sortOrder: 1,
  };
  await mount("settings", { macros: [modifierOnly] });
  assert.equal(
    await presets.count(),
    5,
    "settings: a stored step without keys keeps the page and all presets",
  );
  await unmount();

  const addCard = page.getByRole("link", { name: /macros_add_new_macro/ });
  await mount("settings", { macros: [] });
  assert.equal(await addCard.count(), 1, "settings: an empty list offers a new macro");
  await unmount();

  await mount("settings", { macros: [], initialized: false });
  assert.deepEqual(
    { presets: await presets.count(), addCard: await addCard.count() },
    { presets: 0, addCard: 0 },
    "settings: no presets and no new macro while the macros of the device are not loaded",
  );
  await unmount();

  console.log("Macro menu: phone menu, empty menu, top bar, presets: OK");
} finally {
  await browser.close();
}
