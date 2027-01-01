// The extra CA section in a real browser, against a controllable stand-in for
// the device: every request waits until the test answers it, so answers can come
// late, out of order, or not at all.
import assert from "node:assert/strict";
import { statSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { chromium } from "playwright";
import { rolldown } from "rolldown";

const src = fileURLToPath(new URL("../src/", import.meta.url));
const entry = fileURLToPath(new URL("./extra-ca-section-entry.ts", import.meta.url));
const aliases = {
  "@components/": "components/",
  "@hooks/": "hooks/",
  "@/": "",
};
const mocks = {
  "@hooks/stores": "\0stores",
  "@hooks/useAppNavigation": "\0nav",
  "@hooks/useJsonRpc": "\0jsonrpc",
  "@localizations/messages.js": "\0messages",
  "@localizations/runtime.js": "\0runtime",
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
      name: "extra-ca-test-env",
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
          return "export const useFailsafeModeStore = () => ({ setFailsafeMode() {} });";
        if (id === "\0nav")
          return "export const useDeviceUiNavigation = () => ({ navigateTo: path => window.navigated.push(path) });";
        if (id === "\0jsonrpc")
          return "export const useJsonRpc = () => ({ send: window.rpcSend });";
        if (id === "\0runtime") return 'export const getLocale = () => "en";';
        if (id === "\0notifications")
          return "export default { success() {}, error: text => window.notes.push(text) };";
        if (id === "\0messages")
          return `export const m = new Proxy({}, {
            get: (_, name) => args => String(name) + (args ? JSON.stringify(args) : ""),
          });`;
        if (id === entry)
          return `
        import { createElement } from "react";
        import { createRoot } from "react-dom/client";
        import { flushSync } from "react-dom";
        import { createMemoryRouter, RouterProvider } from "react-router";
        import { ExtraCaSection } from "../src/components/ExtraCaSection";
        let root = null;
        window.mount = () => {
          root = createRoot(document.getElementById("root"));
          const router = createMemoryRouter([{ path: "*", element: createElement(ExtraCaSection) }]);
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

const DAY = 86_400_000;
const cert = (name, over = {}) => ({
  subject: `CN=${name}`,
  issuer: `CN=${name}`,
  notBefore: new Date(Date.now() - 100 * DAY).toISOString(),
  notAfter: new Date(Date.now() + 400 * DAY).toISOString(),
  fingerprint: `FP:${name}`,
  isCA: true,
  ...over,
});
const file = (certificates = [], over = {}) => ({
  status: certificates.length ? "ok" : "absent",
  certificates,
  total: certificates.length,
  unreadable: 0,
  canRemove: certificates.length > 0,
  path: "/userdata/jetkvm/extra-ca.pem",
  restartNeeded: false,
  loaded: certificates.length,
  now: new Date().toISOString(),
  ...over,
});
const checkOf = (certificates, over = {}) => ({
  certificates,
  now: new Date().toISOString(),
  ...over,
});

const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN, headless: true });
try {
  const page = await browser.newPage({ viewport: { width: 900, height: 1200 } });
  page.on("pageerror", error => console.error(error));
  await page.setContent('<div id="root"></div>');
  await page.addScriptTag({ content: output[0].code });
  await page.clock.install();

  // Requests wait in window.pending until the test answers them.
  const open = async (replies = {}) => {
    await page.evaluate(sendOk => {
      window.notes = [];
      window.navigated = [];
      window.pending = [];
      window.sendOk = { ...sendOk };
      window.rpcSend =
        window.rpcSend ??
        ((method, params, callback) => {
          const ok = window.sendOk[method] ?? true;
          window.pending.push({ method, params, callback, done: !ok });
          return Promise.resolve(ok);
        });
      window.mount();
    }, replies);
  };
  const answer = (method, result, { nth = 0 } = {}) =>
    page.evaluate(
      ({ method, result, nth }) => {
        const call = window.pending.filter(c => c.method === method && !c.done)[nth];
        call.done = true;
        call.callback({ jsonrpc: "2.0", id: 1, result });
      },
      { method, result, nth },
    );
  const answerError = (method, data) =>
    page.evaluate(
      ({ method, data }) => {
        const call = window.pending.find(c => c.method === method && !c.done);
        call.done = true;
        call.callback({ jsonrpc: "2.0", id: 1, error: { code: -32603, message: "x", data } });
      },
      { method, data },
    );
  const sent = method =>
    page.evaluate(
      method => window.pending.filter(c => c.method === method).map(c => c.params),
      method,
    );
  const close = () => page.evaluate(() => window.unmount());
  const id = name => page.getByTestId(name);
  // Change the text without the user's own controls, as a paste or a late file read would.
  const force = text =>
    page.evaluate(text => {
      const area = document.querySelector('[data-testid="extra-ca-pem"]');
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value").set.call(area, text);
      area.dispatchEvent(new Event("input", { bubbles: true }));
    }, text);
  const loadEmpty = async () => {
    await open();
    await answer("getExtraCA", file());
    await id("extra-ca-pem").waitFor();
  };

  // 1. Loading, then the editor.
  await open();
  await id("extra-ca-loading").waitFor();
  await answer("getExtraCA", file());
  await id("extra-ca-pem").waitFor();
  assert.equal(await id("extra-ca-loading").count(), 0);
  await close();

  // 2. A late answer for old text never makes the new text savable, and Save sends what was seen.
  await loadEmpty();
  const a = cert("a");
  const b = cert("b");
  await id("extra-ca-pem").fill("TEXT A");
  await id("extra-ca-check").click();
  assert.deepEqual(await sent("checkExtraCA"), [{ pem: "TEXT A" }]);
  assert.equal(
    await id("extra-ca-pem").getAttribute("readonly"),
    "",
    "text is read-only while checking",
  );
  for (const name of ["upload", "check", "clear", "save"])
    assert.equal(
      await id(`extra-ca-${name}`).isDisabled(),
      true,
      `${name} is disabled while checking`,
    );
  await force("TEXT B");
  await answer("checkExtraCA", checkOf([a]));
  await page.waitForTimeout(50);
  assert.equal(await id("extra-ca-card").count(), 0, "the answer for old text shows nothing");
  assert.equal(await id("extra-ca-save").isDisabled(), true, "and does not enable Save");
  assert.equal(await id("extra-ca-pem").inputValue(), "TEXT B");
  await id("extra-ca-check").click();
  await answer("checkExtraCA", checkOf([b]));
  await id("extra-ca-card").waitFor();
  assert.equal(await id("extra-ca-save").isDisabled(), false);
  // An edit after a check withdraws it at once.
  await force("TEXT B plus");
  assert.equal(await id("extra-ca-card").count(), 0);
  assert.equal(await id("extra-ca-save").isDisabled(), true);
  await force("TEXT B");
  assert.equal(
    await id("extra-ca-save").isDisabled(),
    true,
    "going back to the old text does not bring the check back",
  );
  await id("extra-ca-check").click();
  await answer("checkExtraCA", checkOf([b]), { nth: 0 });
  await id("extra-ca-save").click();
  assert.deepEqual(await sent("setExtraCA"), [{ pem: "TEXT B", fingerprints: ["FP:b"] }]);
  assert.equal(
    await id("extra-ca-pem").getAttribute("readonly"),
    "",
    "text is read-only while saving",
  );
  await answer("setExtraCA", file([b], { restartNeeded: true }));
  await id("extra-ca-pending").waitFor();
  assert.equal(await id("extra-ca-pem").count(), 0);
  await close();

  // 3. A failed send is an error now, not a wait.
  await open({ checkExtraCA: false });
  await answer("getExtraCA", file());
  await id("extra-ca-pem").fill("TEXT");
  await id("extra-ca-check").click();
  await page.getByText("extra_ca_error_unsent").waitFor();
  assert.equal(await id("extra-ca-check").isDisabled(), false, "the page is usable again");
  assert.equal(
    await id("extra-ca-pem").getAttribute("aria-describedby"),
    await page.getByRole("alert").first().getAttribute("id"),
    "the error is linked to the text field",
  );
  await close();

  // 4. No answer: a bounded wait.
  await loadEmpty();
  await id("extra-ca-pem").fill("TEXT");
  await id("extra-ca-check").click();
  await page.clock.fastForward(20_000);
  await page.getByText("extra_ca_error_timeout").waitFor();
  assert.equal(await id("extra-ca-check").isDisabled(), false);
  await close();

  // 5. A failed first load stays on the page with a retry.
  await open({ getExtraCA: false });
  await id("extra-ca-load-error").waitFor();
  await page.evaluate(() => (window.sendOk = {}));
  await id("extra-ca-retry").click();
  await answer("getExtraCA", file());
  await id("extra-ca-pem").waitFor();
  await close();

  // 6. Too large: refused in the browser, nothing sent.
  await loadEmpty();
  await id("extra-ca-pem").fill("x".repeat(129 * 1024));
  await id("extra-ca-check").click();
  await page.getByText("extra_ca_error_too_large").waitFor();
  await id("extra-ca-file").setInputFiles({
    name: "big.pem",
    mimeType: "text/plain",
    buffer: Buffer.alloc(129 * 1024, "y"),
  });
  await page.getByText("extra_ca_error_too_large").waitFor();
  assert.equal(
    await id("extra-ca-pem").inputValue(),
    "x".repeat(129 * 1024),
    "the file was not read",
  );
  assert.deepEqual(await sent("checkExtraCA"), []);
  await close();

  // 7. The newest answer for the file wins when answers arrive out of order.
  await open();
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  assert.equal((await sent("getExtraCA")).length, 2, "returning to the page reads the file again");
  await answer("getExtraCA", file([a]), { nth: 1 });
  await id("extra-ca-installed").waitFor();
  await answer("getExtraCA", file(), { nth: 0 });
  await page.waitForTimeout(50);
  assert.equal(await id("extra-ca-installed").count(), 1, "the older answer is dropped");
  await close();

  // 8. Remove: the dialog is named and described; a file that is gone closes it.
  await open();
  await answer("getExtraCA", file([a]));
  await id("extra-ca-remove").click();
  const dialog = page.getByRole("dialog", { name: "extra_ca_remove_title" });
  await dialog.waitFor();
  assert.match(await dialog.getAttribute("aria-describedby"), /./);
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await answer("getExtraCA", file());
  await dialog.waitFor({ state: "detached" });
  await close();

  // 9. Reboot counts as under way only once the device answered.
  await open();
  await answer("getExtraCA", file([a], { restartNeeded: true }));
  await id("extra-ca-reboot").click();
  assert.deepEqual(await sent("reboot"), [{ force: true }]);
  assert.equal(
    await id("extra-ca-rebooting").count(),
    0,
    "not rebooting before the device answers",
  );
  assert.equal(await id("extra-ca-remove").isDisabled(), true, "other actions wait");
  await answerError("reboot", "no");
  await page.waitForFunction(() => window.notes.length === 1);
  assert.equal(await id("extra-ca-rebooting").count(), 0);
  await id("extra-ca-reboot").click();
  await answer("reboot", null, { nth: 0 });
  await id("extra-ca-rebooting").waitFor();
  await close();

  // 10. What the file holds: removal pending, skipped entries, unusable files.
  await open();
  await answer("getExtraCA", file([], { restartNeeded: true, loaded: 1 }));
  await page.getByText("extra_ca_removed_title").waitFor();
  assert.equal(await page.getByText("extra_ca_intro_title").count(), 0);
  await close();

  await open();
  await answer(
    "getExtraCA",
    file(
      [a, cert("leaf", { isCA: false, problem: "not_ca" }), cert("a", { problem: "duplicate" })],
      {
        unreadable: 1,
        loaded: 1,
      },
    ),
  );
  await id("extra-ca-installed").waitFor();
  assert.equal(
    await id("extra-ca-skipped").count(),
    2,
    "skipped entries say why they are not used",
  );
  assert.equal(await id("extra-ca-unreadable").count(), 1);
  await close();

  await open();
  await answer(
    "getExtraCA",
    file([], { status: "unusable", reason: "no_usable", canRemove: true }),
  );
  await id("extra-ca-remove").waitFor();
  assert.equal(await id("extra-ca-pem").count(), 1, "an unusable file can be replaced");
  await close();

  await open();
  await answer(
    "getExtraCA",
    file([], { status: "unusable", reason: "not_regular", canRemove: false }),
  );
  await page.getByText("extra_ca_unusable_not_regular").waitFor();
  assert.equal(await id("extra-ca-remove").count(), 0, "a special file is not removed from here");
  await close();

  // 11. Expiry follows the device clock, not the browser clock.
  await loadEmpty();
  await id("extra-ca-pem").fill("TEXT");
  await id("extra-ca-check").click();
  // The browser says valid for another day; the device is two days ahead.
  const soonExpired = cert("old", { notAfter: new Date(Date.now() + DAY).toISOString() });
  await answer(
    "checkExtraCA",
    checkOf([soonExpired], { now: new Date(Date.now() + 2 * DAY).toISOString() }),
  );
  await id("extra-ca-expired").waitFor();
  assert.match(await id("extra-ca-save").textContent(), /extra_ca_save_expired/);
  await close();

  const notYet = cert("later", { notBefore: new Date(Date.now() + 3 * DAY).toISOString() });
  await loadEmpty();
  await id("extra-ca-pem").fill("TEXT");
  await id("extra-ca-check").click();
  await answer("checkExtraCA", checkOf([notYet]));
  await id("extra-ca-not-yet").waitFor();
  await close();

  // 12. Replace: preview next to the saved file, back out, then confirm. Nothing is removed first.
  const installed = id("extra-ca-installed");
  const replaceDialog = page.getByRole("dialog", { name: "extra_ca_replace_title" });
  const previewB = async () => {
    await id("extra-ca-pem").fill("TEXT B");
    await id("extra-ca-check").click();
    await answer("checkExtraCA", checkOf([b]));
    await id("extra-ca-preview").waitFor();
  };
  const confirmReplace = async () => {
    await id("extra-ca-save").click();
    await replaceDialog.getByRole("button", { name: "extra_ca_replace_save" }).click();
  };
  await open();
  await answer("getExtraCA", file([a]));
  await installed.waitFor();
  assert.equal(await id("extra-ca-pem").count(), 0, "a usable file is not edited unasked");
  await id("extra-ca-replace").click();
  assert.equal(await id("extra-ca-save").isDisabled(), true, "nothing is saved unchecked");
  await previewB();
  assert.match(await id("extra-ca-preview").textContent(), /CN=b/);
  assert.match(await installed.textContent(), /CN=a/, "the saved file is still shown");
  assert.match(await id("extra-ca-save").textContent(), /extra_ca_replace_save/);

  // Cancel in the dialog: nothing is sent, the preview stays.
  await id("extra-ca-save").click();
  await replaceDialog.waitFor();
  assert.deepEqual(await sent("setExtraCA"), [], "Save only asks");
  await replaceDialog.getByRole("button", { name: "cancel" }).click();
  await replaceDialog.waitFor({ state: "detached" });
  assert.deepEqual(await sent("setExtraCA"), []);
  assert.equal(await id("extra-ca-pem").inputValue(), "TEXT B");
  assert.equal(await id("extra-ca-preview").count(), 1);

  // Keep current: the editor closes, and opens empty the next time.
  await id("extra-ca-replace-cancel").click();
  assert.equal(await id("extra-ca-pem").count(), 0);
  assert.equal(await id("extra-ca-preview").count(), 0);
  assert.match(await installed.textContent(), /CN=a/);
  await id("extra-ca-replace").click();
  assert.equal(await id("extra-ca-pem").inputValue(), "");
  assert.equal(await id("extra-ca-preview").count(), 0);

  // A refused replacement keeps the old file and the text to try again.
  await previewB();
  await confirmReplace();
  assert.deepEqual(await sent("setExtraCA"), [{ pem: "TEXT B", fingerprints: ["FP:b"] }]);
  await answerError("setExtraCA", "no space");
  await replaceDialog.waitFor({ state: "detached" });
  await answer("getExtraCA", file([a]));
  assert.match(await installed.textContent(), /CN=a/);
  assert.equal(await id("extra-ca-pem").inputValue(), "TEXT B");

  await confirmReplace();
  await answer("setExtraCA", file([b], { restartNeeded: true }));
  await id("extra-ca-pending").waitFor();
  await replaceDialog.waitFor({ state: "detached" });
  assert.match(await installed.textContent(), /CN=b/);
  assert.equal(await id("extra-ca-pem").count(), 0);
  assert.deepEqual(await sent("removeExtraCA"), []);
  await close();

  // 13. A read sent before a save or a removal, answered after it, is dropped.
  const readOnReturn = async () => {
    const before = (await sent("getExtraCA")).length;
    await page.evaluate(() => window.dispatchEvent(new Event("focus")));
    assert.equal((await sent("getExtraCA")).length, before + 1, "a read is under way");
  };

  await loadEmpty();
  await id("extra-ca-pem").fill("TEXT B");
  await id("extra-ca-check").click();
  await answer("checkExtraCA", checkOf([b]));
  await id("extra-ca-preview").waitFor();
  await readOnReturn();
  await id("extra-ca-save").click();
  await answer("setExtraCA", file([b], { restartNeeded: true }));
  await installed.waitFor();
  await answer("getExtraCA", file()); // as the file was before the save
  await page.waitForTimeout(50);
  assert.equal(await installed.count(), 1, "the saved file stays");
  assert.equal(await id("extra-ca-pem").count(), 0);
  await close();

  await open();
  await answer("getExtraCA", file([a]));
  await installed.waitFor();
  await readOnReturn();
  await id("extra-ca-remove").click();
  await dialog.getByRole("button", { name: "extra_ca_remove", exact: true }).click();
  await answer("removeExtraCA", file([], { restartNeeded: true, loaded: 1 }));
  await page.getByText("extra_ca_removed_title").waitFor();
  await answer("getExtraCA", file([a])); // as the file was before the removal
  await page.waitForTimeout(50);
  assert.equal(await installed.count(), 0, "the removed file does not come back");
  assert.equal(await page.getByText("extra_ca_removed_title").count(), 1);
  await close();

  console.log("extra CA section: ok");
} finally {
  await browser.close();
}
