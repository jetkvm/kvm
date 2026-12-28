import assert from "node:assert/strict";
import { statSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { rolldown } from "rolldown";

const src = fileURLToPath(new URL("../src/", import.meta.url));
const bundle = await rolldown({
  input: `${src}hooks/stores.ts`,
  transform: { define: { "import.meta.env.DEV": "false" } },
  plugins: [
    {
      name: "macros-store-test-env",
      resolveId(source) {
        const prefix = ["@components/", "@/"].find(alias => source.startsWith(alias));
        if (!prefix) return;
        const base = `${src}${prefix === "@/" ? "" : "components/"}${source.slice(prefix.length)}`;
        return ["", ".tsx", ".ts", "/index.ts"]
          .map(ext => base + ext)
          .find(path => statSync(path, { throwIfNoEntry: false })?.isFile());
      },
    },
  ],
});
const { output } = await bundle.generate({ format: "esm" });
await bundle.close();

const items = new Map();
globalThis.localStorage = {
  getItem: key => items.get(key) ?? null,
  setItem: (key, value) => void items.set(key, value),
  removeItem: key => void items.delete(key),
};
const { useMacrosStore } = await import(
  `data:text/javascript;base64,${Buffer.from(output[0].code).toString("base64")}`
);

const stored = [
  { id: "a", name: "A", sortOrder: 1, steps: [{ keys: ["KeyA"], modifiers: [], delay: 50 }] },
];
const added = {
  id: "b",
  name: "B",
  sortOrder: 2,
  steps: [{ keys: ["KeyB"], modifiers: [], delay: 50 }],
};
const saves = [];
let loadAnswer = { error: { message: "read failed" } };
useMacrosStore.getState().setSendFn((method, params, callback) => {
  if (method === "getKeyboardMacros") return callback(loadAnswer);
  saves.push(params.params.macros);
  callback({ result: null });
});
const { loadMacros, saveMacros } = useMacrosStore.getState();
const list = () => useMacrosStore.getState().macros;

console.error = () => {};
await loadMacros();
await assert.rejects(saveMacros([...list(), added]), /not loaded/);
assert.deepEqual(saves, [], "a save after a failed load sends nothing to the device");

loadAnswer = { result: stored };
await loadMacros();
await saveMacros([...list(), added]);
assert.deepEqual(
  saves.map(macros => macros.map(macro => macro.id)),
  [["a", "b"]],
  "a save after a load keeps the macros of the device",
);

console.log("Macros store: no save before the macros are loaded: OK");
