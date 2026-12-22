import { test, expect, type Page } from "@playwright/test";

import {
  callJsonRpc,
  closePasteModal,
  ensureNoPasswordViaAPI,
  ensureRpcReady,
  openPasteModal,
  pasteField,
  restartAppViaSSH,
  skipWithoutDeviceShell,
  sshExec,
  startPaste,
  waitForWebRTCReady,
} from "../helpers";
import {
  captureHardwareState,
  configureTestUSB,
  restoreHardwareState,
  type HardwareState,
} from "../helpers/hardware-state";
import { KEY, createRemoteAgent, skipWithoutRemoteHost } from "./remote-agent";

// A paste is sent to the device at once as text pieces of at most 512
// characters, and the device buffers them. These tests pin what that buys:
// every character lands on the host in order across piece boundaries, no
// single data channel message grows with the text, and a cancel empties the
// device's buffer.

const agent = createRemoteAgent();

test.describe.configure({ mode: "serial" });

let page: Page;
let originalHardware: HardwareState | undefined;

// 512 ASCII characters plus the 5 byte header.
const MAX_TEXT_MESSAGE_BYTES = 512 + 5;

const LETTERS = "abcdefghij";
const LETTER_CODES: Record<string, number> = {
  a: KEY.A,
  b: KEY.B,
  c: KEY.C,
  d: KEY.D,
  e: KEY.E,
  f: KEY.F,
  g: KEY.G,
  h: KEY.H,
  i: KEY.I,
  j: KEY.J,
};
const CODE_LETTERS = Object.fromEntries(
  Object.entries(LETTER_CODES).map(([letter, code]) => [code, letter]),
);

// 520 characters is one full piece and a partial one.
const TEXT = LETTERS.repeat(52);

const replacement = {
  id: "e2e_test_replacement",
  name: "E2E Replacement B",
  sortOrder: 0,
  steps: Array.from({ length: 10 }, () => ({ keys: ["KeyB"], modifiers: [], delay: 50 })),
};

async function typedText(): Promise<string> {
  const events = await agent!.getKeyboardEvents();
  return events
    .filter(e => e.type === "key_press")
    .map(e => CODE_LETTERS[e.code] ?? "?")
    .join("");
}

test.beforeAll(async ({ browser }) => {
  skipWithoutRemoteHost();
  await Promise.all([agent!.ensureDeployed(), ensureNoPasswordViaAPI()]);

  page = await browser.newPage();
  // Record the largest hidrpc message the page sends.
  await page.addInitScript(() => {
    const send = RTCDataChannel.prototype.send;
    (window as unknown as { __maxHidRpcMessage: number }).__maxHidRpcMessage = 0;
    RTCDataChannel.prototype.send = function (this: RTCDataChannel, data: never) {
      if (this.label === "hidrpc") {
        const size = (data as ArrayBuffer).byteLength ?? 0;
        const w = window as unknown as { __maxHidRpcMessage: number };
        w.__maxHidRpcMessage = Math.max(w.__maxHidRpcMessage, size);
      }
      return send.call(this, data);
    };
  });
  await page.goto("/", { waitUntil: "networkidle" });
  await waitForWebRTCReady(page);
  await ensureRpcReady(page);
  originalHardware = await captureHardwareState(page);
  await configureTestUSB(page, originalHardware);
  // Terminal channels settle focus shortly after the initial connection.
  await page.waitForTimeout(1_000);
  await expect
    .poll(async () => (await agent!.getJetKVMInputDevices()).some(d => d.type === "keyboard"), {
      timeout: 30_000,
    })
    .toBe(true);
});

test.afterAll(async () => {
  try {
    if (page && originalHardware) await restoreHardwareState(page, originalHardware);
  } finally {
    if (page) await page.close();
  }
});

test("a paste longer than one piece lands on the host in full and in order", async () => {
  test.setTimeout(90_000);
  await agent!.clearKeyboardEvents();

  const confirm = await startPaste(page, TEXT);

  await expect
    .poll(async () => (await typedText()).length, {
      message: "host should receive every character",
      timeout: 60_000,
      intervals: [500],
    })
    .toBeGreaterThanOrEqual(TEXT.length);

  expect(await typedText()).toBe(TEXT);

  // The paste is reported finished once the last piece is done.
  await expect(confirm).toBeEnabled({ timeout: 5_000 });

  const maxMessage = await page.evaluate(
    () => (window as unknown as { __maxHidRpcMessage: number }).__maxHidRpcMessage,
  );
  expect(maxMessage, "no hidrpc message should carry more than one piece").toBeLessThanOrEqual(
    MAX_TEXT_MESSAGE_BYTES,
  );

  await closePasteModal(page);
});

test("cancelling after reopening the paste popover stops and releases the keyboard", async () => {
  test.setTimeout(60_000);
  await agent!.clearKeyboardEvents();

  await startPaste(page, TEXT);

  await expect
    .poll(async () => (await typedText()).length, { timeout: 15_000, intervals: [200] })
    .toBeGreaterThanOrEqual(20);

  await closePasteModal(page);
  await openPasteModal(page);

  await page
    .getByRole("button", { name: /^cancel$/i })
    .last()
    .click();

  // Nothing keeps arriving after the cancel.
  await page.waitForTimeout(1_000);
  const afterCancel = await typedText();
  await page.waitForTimeout(3_000);
  expect(await typedText()).toBe(afterCancel);
  expect(afterCancel.length).toBeLessThan(TEXT.length);
  expect(TEXT.startsWith(afterCancel)).toBe(true);

  const keysDown = (await callJsonRpc(page, "getKeyDownState")) as { keys: number[] };
  expect(keysDown.keys.filter(k => k !== 0)).toEqual([]);
  await expect(pasteField(page)).toHaveCount(0);
});

test("a toolbar macro cannot be interrupted by a previous paste", async () => {
  test.setTimeout(60_000);
  const saved = (await callJsonRpc(page, "getKeyboardMacros")) as object[];
  try {
    await callJsonRpc(page, "setKeyboardMacros", { params: { macros: [...saved, replacement] } });
    await page.reload({ waitUntil: "networkidle" });
    await waitForWebRTCReady(page);
    await ensureRpcReady(page);
    await page.waitForTimeout(1_000);
    await agent!.clearKeyboardEvents();
    await startPaste(page, "a".repeat(200));
    await expect.poll(typedText, { timeout: 10_000 }).toMatch(/^a{10,199}$/);

    // Closing the popover leaves the paste running. A different hook instance
    // in the toolbar must cancel it before starting the replacement macro.
    await closePasteModal(page);
    await page.getByRole("button", { name: replacement.name, exact: true }).click();
    await expect.poll(typedText, { timeout: 15_000 }).toMatch(/^a{10,199}b{10}$/);
    const completed = await typedText();
    await page.waitForTimeout(5_000);
    expect(await typedText()).toBe(completed);
    const keysDown = (await callJsonRpc(page, "getKeyDownState")) as { keys: number[] };
    expect(keysDown.keys.filter(k => k !== 0)).toEqual([]);
  } finally {
    await callJsonRpc(page, "setKeyboardMacros", { params: { macros: saved } });
  }
});

test("a macro that starts while phone keyboard text is typed lets the text finish", async () => {
  test.setTimeout(60_000);
  const saved = (await callJsonRpc(page, "getKeyboardMacros")) as object[];
  const text = "a".repeat(100);
  try {
    await callJsonRpc(page, "setKeyboardMacros", { params: { macros: [...saved, replacement] } });
    await page.reload({ waitUntil: "networkidle" });
    await waitForWebRTCReady(page);
    await ensureRpcReady(page);
    await page.setViewportSize({ width: 390, height: 664 });
    await page.getByTestId("virtual-keyboard-phone-open").click();
    await expect(page.getByTestId("virtual-keyboard-phone-input")).toBeFocused();
    await agent!.clearKeyboardEvents();
    await page.keyboard.insertText(text);
    await expect.poll(typedText, { timeout: 10_000, intervals: [100] }).toMatch(/^a{5,99}$/);
    await page
      .getByTestId("virtual-keyboard-phone")
      .getByRole("button", { name: "Macros", exact: true })
      .click();
    await page
      .getByTestId("virtual-keyboard-phone-macros")
      .getByRole("menuitem", { name: replacement.name, exact: true })
      .click();
    await expect.poll(typedText, { timeout: 20_000 }).toBe(text + "b".repeat(10));
  } finally {
    await page.setViewportSize({ width: 1280, height: 720 });
    await callJsonRpc(page, "setKeyboardMacros", { params: { macros: saved } });
  }
});

test("a stored macro with more than 6 keys in a step shows an error, types nothing, and can be repaired", async () => {
  test.setTimeout(120_000);
  await skipWithoutDeviceShell();
  const oversized = {
    id: "e2e_test_seven_keys",
    name: "E2E Seven Keys",
    sortOrder: 0,
    steps: [
      {
        keys: ["KeyA", "KeyB", "KeyC", "KeyD", "KeyE", "KeyF", "KeyG"],
        modifiers: [],
        delay: 50,
      },
    ],
  };
  const otherOversized = {
    ...oversized,
    id: "e2e_test_seven_keys_2",
    name: "E2E Other Seven Keys",
  };
  const writeConfig = (text: string) =>
    `echo ${Buffer.from(text).toString("base64")} | base64 -d > /userdata/kvm_config.json && sync`;
  const reconnect = async () => {
    await page.goto("/", { waitUntil: "networkidle" });
    await waitForWebRTCReady(page);
    await ensureRpcReady(page);
  };
  const original = await sshExec("cat /userdata/kvm_config.json");
  try {
    await expect(
      callJsonRpc(page, "setKeyboardMacros", { params: { macros: [oversized] } }),
    ).rejects.toThrow(/too many keys in step \(max 6\)/);

    const config = JSON.parse(original);
    config.keyboard_macros = [oversized, otherOversized];
    await restartAppViaSSH({ beforeStart: writeConfig(JSON.stringify(config)) });
    await reconnect();
    await expect
      .poll(async () => (await agent!.getJetKVMInputDevices()).some(d => d.type === "keyboard"), {
        timeout: 30_000,
      })
      .toBe(true);
    await page.waitForTimeout(1_000);

    await agent!.clearKeyboardEvents();
    await page.getByRole("button", { name: oversized.name, exact: true }).click();
    await expect(
      page.getByText("The macro did not run because a step has more than 6 keys."),
    ).toBeVisible();
    await page.waitForTimeout(2_000);
    expect(await typedText()).toBe("");

    await page.goto("/settings/macros", { waitUntil: "networkidle" });
    await page.getByRole("button", { name: `Edit macro ${oversized.name}` }).click();
    await page.getByRole("button", { name: "Save Macro" }).click();
    await expect(page.getByText("Please fix the validation errors")).toBeVisible();
    const keyG = page.locator("span", { has: page.getByText(/^g$/i) });
    await keyG.getByRole("button").click();
    await expect(keyG).toHaveCount(0);
    await page.getByRole("button", { name: "Save Macro" }).click();
    await expect(page.getByText(`Macro "${oversized.name}" updated successfully`)).toBeVisible();

    await reconnect();
    await page.waitForTimeout(1_000);
    await agent!.clearKeyboardEvents();
    await page.getByRole("button", { name: oversized.name, exact: true }).click();
    await expect
      .poll(async () => (await typedText()).split("").sort().join(""), { timeout: 10_000 })
      .toBe("abcdef");
  } finally {
    await restartAppViaSSH({ beforeStart: writeConfig(original) });
    await reconnect();
  }
});
