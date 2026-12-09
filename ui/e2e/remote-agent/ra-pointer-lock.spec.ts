import { test, expect, type Page } from "@playwright/test";
import {
  captureHardwareState,
  configureTestUSB,
  restoreHardwareState,
  type HardwareState,
} from "../helpers/hardware-state";
import { callJsonRpc, ensureNoPasswordViaAPI, waitForWebRTCReady } from "../helpers";
import { waitForVideoDimensions } from "../helpers/video";
import { createRemoteAgent, skipWithoutRemoteHost } from "./remote-agent";
import { remoteHostSetDPMS } from "./shared";

const agent = createRemoteAgent();
const origin = process.env.JETKVM_URL ? new URL(process.env.JETKVM_URL).origin : "";

const ABSOLUTE = { absolute_mouse: true, relative_mouse: false };
const RELATIVE = { absolute_mouse: false, relative_mouse: true };

test.use({
  channel: "chromium",
  launchOptions: { args: [`--unsafely-treat-insecure-origin-as-secure=${origin}`] },
});

test.describe.configure({ mode: "serial" });

let originalHardware: HardwareState | undefined;

async function mice(page: Page) {
  const devices = (await callJsonRpc(page, "getUsbDevices")) as Record<string, boolean>;
  return { absolute_mouse: devices.absolute_mouse, relative_mouse: devices.relative_mouse };
}

async function setMice(page: Page, set: typeof ABSOLUTE) {
  const devices = (await callJsonRpc(page, "getUsbDevices")) as Record<string, boolean>;
  if (devices.absolute_mouse === set.absolute_mouse) return;
  await callJsonRpc(page, "setUsbDevices", { devices: { ...devices, ...set } }, 30_000);
}

async function openSession(page: Page, set: typeof ABSOLUTE) {
  await page.goto("/", { waitUntil: "networkidle" });
  await waitForWebRTCReady(page);
  await setMice(page, set);
  await page.reload({ waitUntil: "networkidle" });
  await waitForWebRTCReady(page);
  await waitForVideoDimensions(page, 30_000);
  await agent!.waitForInputDevices(
    ["keyboard", set.relative_mouse ? "relative_mouse" : "absolute_mouse"],
    30_000,
  );
}

const pointerLocked = (page: Page) =>
  page.evaluate(() => document.pointerLockElement === document.querySelector("video"));

const inFullscreen = (page: Page) => page.evaluate(() => document.fullscreenElement !== null);

const fullscreenButton = (page: Page) =>
  page.getByRole("button", { name: "Full screen", exact: true });

async function lockPointer(page: Page) {
  await page.getByTestId("pointer-lock").click();
  await expect.poll(() => pointerLocked(page)).toBe(true);
  await expect(page.getByTestId("pointer-lock")).toHaveCount(0);
}

async function unlockPointer(page: Page) {
  await page.evaluate(() => document.exitPointerLock());
  await expect.poll(() => pointerLocked(page)).toBe(false);
}

async function leaveFullscreen(page: Page) {
  await page.evaluate(async () => {
    await document.exitFullscreen();
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  });
}

type KeyboardUnlockCount = Window & { keyboardUnlocks?: number };

async function countKeyboardUnlocks(page: Page) {
  await page.evaluate(() => {
    const keyboard = (navigator as Navigator & { keyboard: { unlock: () => void } }).keyboard;
    const unlock = keyboard.unlock.bind(keyboard);
    const counter = window as KeyboardUnlockCount;
    counter.keyboardUnlocks = 0;
    keyboard.unlock = () => {
      counter.keyboardUnlocks = (counter.keyboardUnlocks ?? 0) + 1;
      unlock();
    };
  });
}

const keyboardUnlocks = (page: Page) =>
  page.evaluate(() => (window as KeyboardUnlockCount).keyboardUnlocks);

async function pointerMoveReachesTarget(page: Page, type: "mouse_move_rel" | "mouse_move_abs") {
  const box = (await page.locator("video").boundingBox())!;
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await expect(async () => {
    const events = await agent!.expectMouseMove(async () => {
      await page.mouse.move(x - 40, y - 40);
      await page.mouse.move(x + 40, y + 40, { steps: 8 });
    }, 2000);
    expect(events.map(ev => ev.type)).toContain(type);
  }).toPass({ timeout: 30_000 });
}

async function mouseEventsSettled() {
  let count = -1;
  await expect
    .poll(
      async () => {
        const now = (await agent!.getMouseEvents()).length;
        const settled = now === count;
        count = now;
        return settled;
      },
      { intervals: [250] },
    )
    .toBe(true);
}

async function fastMoveReachesTarget(page: Page) {
  const REL_X = 0x00;
  const box = (await page.locator("video").boundingBox())!;
  const x = Math.round(box.x + box.width / 2);
  const y = Math.round(box.y + box.height / 2);
  await agent!.expectMouseMove(() => page.mouse.move(x - 150, y), 2000);
  await mouseEventsSettled();
  await agent!.clearMouseEvents();
  await page.mouse.move(x + 150, y);
  await expect
    .poll(async () =>
      (await agent!.getMouseEvents())
        .filter(ev => ev.type === "mouse_move_rel" && ev.code === REL_X)
        .reduce((sum, ev) => sum + ev.value, 0),
    )
    .toBe(300);
}

async function unlockReleasesHeldButton(page: Page) {
  const BTN_LEFT = 0x110;
  await agent!.clearMouseEvents();
  await page.mouse.down();
  await agent!.waitForMouseEvent(
    ev => ev.type === "mouse_button" && ev.code === BTN_LEFT && ev.value === 1,
  );
  await agent!.clearMouseEvents();
  await unlockPointer(page);
  await agent!.waitForMouseEvent(
    ev => ev.type === "mouse_button" && ev.code === BTN_LEFT && ev.value === 0,
  );
  await page.mouse.up();
}

function wakeTargetDisplay() {
  try {
    remoteHostSetDPMS(false);
  } catch {
    return;
  }
}

test.beforeAll(async ({ browser }) => {
  skipWithoutRemoteHost();
  await Promise.all([agent!.ensureDeployed(), ensureNoPasswordViaAPI()]);
  const page = await browser.newPage();
  try {
    await page.goto("/");
    await waitForWebRTCReady(page);
    originalHardware = await captureHardwareState(page);
    await configureTestUSB(page, originalHardware);
  } finally {
    await page.close();
  }
  wakeTargetDisplay();
});

test.afterAll(async ({ browser }) => {
  if (!originalHardware) return;
  const page = await browser.newPage();
  try {
    await restoreHardwareState(page, originalHardware);
  } finally {
    await page.close();
  }
});

test("pointer lock in absolute mode sends relative movement without a USB reconnect", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await openSession(page, ABSOLUTE);
  const connected = await agent!.expectJetKVMConnected();

  await expect(page.getByTestId("pointer-lock")).toHaveCount(0);
  await fullscreenButton(page).click();
  await expect.poll(() => inFullscreen(page)).toBe(true);
  expect(await pointerLocked(page)).toBe(false);

  await lockPointer(page);
  await pointerMoveReachesTarget(page, "mouse_move_rel");
  await fastMoveReachesTarget(page);

  await unlockReleasesHeldButton(page);
  await expect(page.getByTestId("pointer-lock")).toBeVisible();
  await pointerMoveReachesTarget(page, "mouse_move_abs");

  await leaveFullscreen(page);
  await expect(page.getByTestId("pointer-lock")).toHaveCount(0);

  await countKeyboardUnlocks(page);
  await fullscreenButton(page).dblclick();
  await expect.poll(() => inFullscreen(page)).toBe(true);
  await expect(page.getByTestId("pointer-lock")).toBeVisible();
  expect(await keyboardUnlocks(page)).toBe(0);

  expect(await mice(page)).toEqual(ABSOLUTE);
  expect(await agent!.expectJetKVMConnected()).toEqual(connected);
});

test("pointer lock in relative mode sends relative movement", async ({ page }) => {
  test.setTimeout(180_000);
  await openSession(page, RELATIVE);

  await expect(page.getByTestId("pointer-lock")).toHaveCount(0);
  await fullscreenButton(page).click();
  await expect.poll(() => pointerLocked(page)).toBe(true);
  await expect.poll(() => inFullscreen(page)).toBe(true);
  await pointerMoveReachesTarget(page, "mouse_move_rel");

  await unlockPointer(page);
  await lockPointer(page);
  await pointerMoveReachesTarget(page, "mouse_move_rel");

  await unlockPointer(page);
  await pointerMoveReachesTarget(page, "mouse_move_rel");
  expect(await mice(page)).toEqual(RELATIVE);
});
