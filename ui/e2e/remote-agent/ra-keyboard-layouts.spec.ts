import {
  captureHardwareState,
  configureTestUSB,
  restoreHardwareState,
  type HardwareState,
} from "../helpers/hardware-state";
import { test, expect, type Page } from "@playwright/test";
import {
  callJsonRpc,
  closePasteModal,
  ensureNoPasswordViaAPI,
  ensureRpcReady,
  openPasteModal,
  pasteField,
  startPaste,
  waitForWebRTCReady,
} from "../helpers";
import { KEY, createRemoteAgent, skipWithoutRemoteHost } from "./remote-agent";

const agent = createRemoteAgent();

test.describe.configure({ mode: "serial" });

let page: Page;
let originalHardware: HardwareState | undefined;
let originalLayout = "en-US";

const { LEFT_SHIFT: SHIFT, RIGHT_ALT: ALTGR, GRAVE, KEY_102ND } = KEY;

async function pressedCodes(): Promise<number[]> {
  const events = await agent!.getKeyboardEvents();
  return events.filter(e => e.type === "key_press").map(e => e.code);
}

async function selectLayout(id: string): Promise<void> {
  await callJsonRpc(page, "setKeyboardLayout", { layout: id });
  await page.reload({ waitUntil: "networkidle" });
  await waitForWebRTCReady(page);
  await ensureRpcReady(page);
  await page.waitForTimeout(1_000);
}

async function paste(text: string, expectedPresses: number): Promise<number[]> {
  await agent!.clearKeyboardEvents();
  await startPaste(page, text);
  await expect
    .poll(async () => (await pressedCodes()).length, { timeout: 30_000, intervals: [300] })
    .toBeGreaterThanOrEqual(expectedPresses);
  await page.waitForTimeout(500);
  await closePasteModal(page);
  return pressedCodes();
}

function virtualKey(code: string) {
  return page.locator(`[data-code="${code}"]`).first();
}

test.beforeAll(async ({ browser }) => {
  skipWithoutRemoteHost();
  await Promise.all([agent!.ensureDeployed(), ensureNoPasswordViaAPI()]);
  page = await browser.newPage();
  await page.goto("/", { waitUntil: "networkidle" });
  await waitForWebRTCReady(page);
  await ensureRpcReady(page);
  originalHardware = await captureHardwareState(page);
  originalLayout = (await callJsonRpc(page, "getKeyboardLayout")) as string;
  await configureTestUSB(page, originalHardware);
  await page.waitForTimeout(1_000);
  await expect
    .poll(async () => (await agent!.getJetKVMInputDevices()).some(d => d.type === "keyboard"), {
      timeout: 30_000,
    })
    .toBe(true);
});

test.afterAll(async () => {
  try {
    if (page) await callJsonRpc(page, "setKeyboardLayout", { layout: originalLayout });
    if (page && originalHardware) await restoreHardwareState(page, originalHardware);
  } finally {
    if (page) await page.close();
  }
});

test("the device lists every built-in layout and refuses an unknown one", async () => {
  const layouts = (await callJsonRpc(page, "getKeyboardLayouts")) as { id: string }[];
  expect(layouts.map(l => l.id)).toEqual(
    expect.arrayContaining(["de-DE", "en-UK", "en-US", "fr-FR", "ja-JP", "nl-BE"]),
  );
  expect(layouts).toHaveLength(21);
  await expect(callJsonRpc(page, "setKeyboardLayout", { layout: "xx-XX" })).rejects.toThrow();
});

test("German paste sends the German key for each character", async () => {
  test.setTimeout(60_000);
  await selectLayout("de-DE");
  const presses = await paste("zy/@â^ ", 11);
  expect(presses).toEqual([
    KEY.Y,
    KEY.Z,
    SHIFT,
    KEY.KEY_7,
    ALTGR,
    KEY.Q,
    GRAVE,
    KEY.A,
    GRAVE,
    KEY.SPACE,
    KEY.SPACE,
  ]);
});

test("UK paste types backslash on the key next to left Shift", async () => {
  test.setTimeout(60_000);
  await selectLayout("en-UK");
  expect(await paste("\\|#", 4)).toEqual([KEY_102ND, SHIFT, KEY_102ND, KEY.BACKSLASH]);
});

test("Japanese paste uses the JIS symbol positions", async () => {
  test.setTimeout(60_000);
  await selectLayout("ja-JP");
  expect(await paste("@(", 3)).toEqual([KEY.LEFT_BRACE, SHIFT, KEY.KEY_8]);
});

test("paste marks characters the layout cannot type", async () => {
  await selectLayout("ru-RU");
  await openPasteModal(page);
  await pasteField(page).fill("фыa");
  await expect(page.getByText("The following characters won't be pasted: a")).toBeVisible();
  await closePasteModal(page);
});

test("the virtual keyboard shows the layout and types its keys", async () => {
  test.setTimeout(60_000);
  await selectLayout("de-DE");
  await page.getByRole("button", { name: "Virtual Keyboard" }).first().click();

  await expect(virtualKey("KeyY")).toHaveAttribute("aria-label", "z");
  await expect(virtualKey("IntlBackslash")).toBeVisible();
  await expect(virtualKey("KeyQ")).toContainText("@");

  await agent!.clearKeyboardEvents();
  await virtualKey("KeyY").click();
  await expect.poll(pressedCodes, { timeout: 5_000 }).toEqual([KEY.Y]);

  await virtualKey("ShiftLeft").click();
  await expect(virtualKey("KeyY")).toHaveAttribute("aria-label", "Z");
  await expect(virtualKey("Digit7")).toHaveAttribute("aria-label", "/");
  await virtualKey("ShiftLeft").click();
  await expect(virtualKey("KeyY")).toHaveAttribute("aria-label", "z");

  await selectLayout("en-US");
  await page.getByRole("button", { name: "Virtual Keyboard" }).first().click();
  await expect(virtualKey("IntlBackslash")).toHaveCount(0);
  await expect(virtualKey("KeyY")).toHaveAttribute("aria-label", "y");
});

async function openPhoneKeyboard(layout: string) {
  await selectLayout(layout);
  await page.setViewportSize({ width: 390, height: 664 });
  await page.locator("button:visible", { hasText: "Virtual Keyboard" }).first().click();
  const phone = page.getByTestId("virtual-keyboard-phone");
  await expect(phone).toBeVisible();
  const input = page.getByTestId("virtual-keyboard-phone-input");
  await expect(input).toBeFocused();
  return { phone, input, key: (code: string) => phone.locator(`[data-code="${code}"]`) };
}

async function compose(steps: string[]) {
  await page.evaluate(values => {
    const field = document.querySelector<HTMLTextAreaElement>(
      "[data-testid=virtual-keyboard-phone-input]",
    )!;
    const base = field.value;
    field.dispatchEvent(new CompositionEvent("compositionstart", { bubbles: true }));
    for (const value of values) {
      field.value = base + value;
      field.dispatchEvent(new InputEvent("input", { bubbles: true, isComposing: true }));
    }
    field.dispatchEvent(new CompositionEvent("compositionend", { bubbles: true }));
  }, steps);
}

test.describe("phone keyboard", () => {
  test.describe.configure({ timeout: 60_000 });

  test.afterEach(async () => {
    await page.setViewportSize({ width: 1280, height: 720 });
  });

  test("text from the phone keyboard reaches the host through the layout", async () => {
    await openPhoneKeyboard("de-DE");
    await agent!.clearKeyboardEvents();
    await page.keyboard.insertText("zy@");
    await page.keyboard.press("Backspace");
    await page.keyboard.press("Enter");
    await expect
      .poll(pressedCodes, { timeout: 5_000 })
      .toEqual([KEY.Y, KEY.Z, ALTGR, KEY.Q, KEY.BACKSPACE, KEY.ENTER]);
  });

  test("a tapped Ctrl applies to the next typed character only", async () => {
    const { key } = await openPhoneKeyboard("en-US");
    await agent!.clearKeyboardEvents();
    await key("ControlLeft").dispatchEvent("pointerdown");
    await page.keyboard.insertText("c");
    await page.keyboard.insertText("v");
    await expect.poll(pressedCodes, { timeout: 5_000 }).toEqual([KEY.LEFT_CTRL, KEY.C, KEY.V]);
    await expect
      .poll(async () => (await agent!.getKeyboardEvents()).map(e => [e.type, e.code]))
      .toEqual([
        ["key_press", KEY.LEFT_CTRL],
        ["key_press", KEY.C],
        ["key_release", KEY.C],
        ["key_release", KEY.LEFT_CTRL],
        ["key_press", KEY.V],
        ["key_release", KEY.V],
      ]);
  });

  test("composed text is typed as it changes and never deletes text it did not type", async () => {
    const { phone } = await openPhoneKeyboard("en-US");
    await agent!.clearKeyboardEvents();
    await compose(["l", "ls"]);
    await compose(["か", "かん", "漢字"]);
    await expect.poll(pressedCodes, { timeout: 5_000 }).toEqual([KEY.L, KEY.S]);
    await page.waitForTimeout(500);
    expect(await pressedCodes()).toEqual([KEY.L, KEY.S]);
    await expect(phone.getByTestId("virtual-keyboard-phone-skipped")).toContainText("漢字");
  });

  test("dragging the phone d-pad repeats the arrow until the finger lifts", async () => {
    const { phone } = await openPhoneKeyboard("en-US");
    const box = (await phone.getByTestId("virtual-keyboard-phone-dpad").boundingBox())!;
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;
    await agent!.clearKeyboardEvents();
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x, y - 30, { steps: 4 });
    await page.mouse.move(x + 40, y, { steps: 4 });
    await page.waitForTimeout(800);
    await page.mouse.up();
    await page.waitForTimeout(500);
    const pressed = await pressedCodes();
    expect(pressed[0]).toBe(KEY.UP);
    expect(pressed.slice(1).length).toBeGreaterThanOrEqual(3);
    expect(new Set(pressed.slice(1))).toEqual(new Set([KEY.RIGHT]));
    await page.waitForTimeout(500);
    expect(await pressedCodes()).toEqual(pressed);
  });

  test("the phone Fn page sends function keys", async () => {
    const { key } = await openPhoneKeyboard("en-US");
    await key("Fn").dispatchEvent("pointerdown");
    await agent!.clearKeyboardEvents();
    await key("F5").dispatchEvent("pointerdown");
    await expect.poll(pressedCodes, { timeout: 5_000 }).toEqual([KEY.F5]);
  });
});
