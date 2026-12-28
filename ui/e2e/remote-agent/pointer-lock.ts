import { test, expect, type Page } from "@playwright/test";

import {
  callJsonRpc,
  ensureNoPasswordViaAPI,
  storeInputLockExplained,
  storeMouseMode,
  waitForWebRTCReady,
} from "../helpers";
import {
  captureHardwareState,
  configureTestUSB,
  restoreHardwareState,
  type HardwareState,
} from "../helpers/hardware-state";
import { waitForVideoDimensions } from "../helpers/video";
import {
  createRemoteAgent,
  skipWithoutRemoteHost,
  type MouseEvent as RAMouseEvent,
} from "./remote-agent";
import { remoteHostSetDPMS } from "./shared";

const agent = createRemoteAgent();

const BOTH = { absolute_mouse: true, relative_mouse: true };
const ABSOLUTE_ONLY = { absolute_mouse: true, relative_mouse: false };

type Mice = typeof BOTH;

async function mice(page: Page): Promise<Mice> {
  const devices = (await callJsonRpc(page, "getUsbDevices")) as Record<string, boolean>;
  return { absolute_mouse: devices.absolute_mouse, relative_mouse: devices.relative_mouse };
}

async function setMice(page: Page, set: Mice) {
  const devices = (await callJsonRpc(page, "getUsbDevices")) as Record<string, boolean>;
  if (
    devices.absolute_mouse === set.absolute_mouse &&
    devices.relative_mouse === set.relative_mouse
  ) {
    return;
  }
  await callJsonRpc(page, "setUsbDevices", { devices: { ...devices, ...set } }, 30_000);
}

async function openSession(
  page: Page,
  set: Mice,
  mode: "absolute" | "relative",
  secure: boolean,
  lockExplained = true,
) {
  await page.goto("/", { waitUntil: "networkidle" });
  expect(await page.evaluate(() => window.isSecureContext)).toBe(secure);
  await waitForWebRTCReady(page);
  await setMice(page, set);
  await storeMouseMode(page, mode);
  await storeInputLockExplained(page, lockExplained);
  await page.reload({ waitUntil: "networkidle" });
  await waitForWebRTCReady(page);
  await waitForVideoDimensions(page, 30_000);
  await agent!.waitForInputDevices(
    [
      "keyboard",
      ...(set.absolute_mouse ? ["absolute_mouse"] : []),
      ...(set.relative_mouse ? ["relative_mouse"] : []),
    ],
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

const moveType = {
  "relative mouse": "mouse_move_rel",
  "absolute mouse": "mouse_move_abs",
} as const;

async function pointerMoveReachesTarget(page: Page, mouse: keyof typeof moveType) {
  const box = (await page.locator("video").boundingBox())!;
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await expect(async () => {
    const events = await agent!.expectMouseMove(async () => {
      await page.mouse.move(x - 40, y - 40);
      await page.mouse.move(x + 40, y + 40, { steps: 8 });
    }, 2000);
    expect(events.map(ev => [ev.type, ev.device.endsWith(`(${mouse})`)])).toContainEqual([
      moveType[mouse],
      true,
    ]);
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
  const leftButton = (value: number) => (ev: RAMouseEvent) =>
    ev.type === "mouse_button" &&
    ev.code === BTN_LEFT &&
    ev.value === value &&
    ev.device.endsWith("(relative mouse)");
  await agent!.clearMouseEvents();
  await page.mouse.down();
  await agent!.waitForMouseEvent(leftButton(1));
  await agent!.clearMouseEvents();
  await unlockPointer(page);
  await agent!.waitForMouseEvent(leftButton(0));
  await page.mouse.up();
}

function wakeTargetDisplay() {
  try {
    remoteHostSetDPMS(false);
  } catch {
    return;
  }
}

export function pointerLockTests(secure: boolean) {
  test.describe.configure({ mode: "serial" });

  let originalHardware: HardwareState | undefined;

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

  test("pointer lock in absolute mode moves the relative mouse without a USB reconnect", async ({
    page,
  }) => {
    test.setTimeout(180_000);
    await openSession(page, BOTH, "absolute", secure);
    const connected = await agent!.expectJetKVMConnected();

    await expect(page.getByTestId("pointer-lock")).toHaveCount(0);
    await fullscreenButton(page).click();
    await expect.poll(() => inFullscreen(page)).toBe(true);
    expect(await pointerLocked(page)).toBe(false);

    await lockPointer(page);
    await pointerMoveReachesTarget(page, "relative mouse");
    await fastMoveReachesTarget(page);

    await unlockReleasesHeldButton(page);
    await expect(page.getByTestId("pointer-lock")).toBeVisible();
    await pointerMoveReachesTarget(page, "absolute mouse");

    await leaveFullscreen(page);
    await expect(page.getByTestId("pointer-lock")).toHaveCount(0);

    if (secure) await countKeyboardUnlocks(page);
    await fullscreenButton(page).dblclick();
    await expect.poll(() => inFullscreen(page)).toBe(true);
    await expect(page.getByTestId("pointer-lock")).toBeVisible();
    if (secure) expect(await keyboardUnlocks(page)).toBe(0);

    await expect(page.getByTestId("pointer-lock")).toHaveCount(0, { timeout: 10_000 });
    expect(await inFullscreen(page)).toBe(true);
    expect(await pointerLocked(page)).toBe(false);

    expect(await mice(page)).toEqual(BOTH);
    expect(await agent!.expectJetKVMConnected()).toEqual(connected);
  });

  test("the first fullscreen explains the locks in a dialog and later ones offer the banner", async ({
    page,
  }) => {
    test.setTimeout(180_000);
    await openSession(page, BOTH, "absolute", secure, false);
    const dialog = page.getByTestId("input-lock-dialog");

    await fullscreenButton(page).click();
    await expect.poll(() => inFullscreen(page)).toBe(true);
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText("go to the target computer")).toHaveCount(secure ? 1 : 0);
    await page.waitForTimeout(6000);
    await expect(dialog).toBeVisible();
    expect(await pointerLocked(page)).toBe(false);

    await dialog.getByTestId("pointer-lock").click();
    await expect.poll(() => pointerLocked(page)).toBe(true);
    await expect(dialog).toHaveCount(0);
    await pointerMoveReachesTarget(page, "relative mouse");

    await unlockPointer(page);
    await expect(page.getByTestId("pointer-lock")).toBeVisible();
    await expect(
      page.getByText(
        secure ? "Keyboard locked. Hold Esc to unlock." : "Keep the pointer on the target computer",
      ),
    ).toBeVisible();
    await expect(dialog).toHaveCount(0);

    await leaveFullscreen(page);
    await fullscreenButton(page).click();
    await expect.poll(() => inFullscreen(page)).toBe(true);
    await expect(page.getByTestId("pointer-lock")).toBeVisible();
    await expect(dialog).toHaveCount(0);
  });

  test("pointer lock in relative mode moves the relative mouse", async ({ page }) => {
    test.setTimeout(180_000);
    await openSession(page, BOTH, "relative", secure);

    await expect(page.getByTestId("pointer-lock")).toHaveCount(0);
    await fullscreenButton(page).click();
    await expect.poll(() => pointerLocked(page)).toBe(true);
    await expect.poll(() => inFullscreen(page)).toBe(true);
    await expect(
      page.getByText(secure ? "Keyboard and pointer locked" : "Pointer lock enabled"),
    ).toBeVisible();
    await pointerMoveReachesTarget(page, "relative mouse");

    await unlockPointer(page);
    await lockPointer(page);
    await pointerMoveReachesTarget(page, "relative mouse");

    await unlockPointer(page);
    await pointerMoveReachesTarget(page, "relative mouse");
    expect(await mice(page)).toEqual(BOTH);
  });

  test("without the relative mouse, fullscreen offers no pointer lock and relative mode moves the absolute mouse", async ({
    page,
  }) => {
    test.setTimeout(180_000);
    await openSession(page, ABSOLUTE_ONLY, "relative", secure);

    await fullscreenButton(page).click();
    await expect.poll(() => inFullscreen(page)).toBe(true);
    await pointerMoveReachesTarget(page, "absolute mouse");
    await expect(page.getByTestId("pointer-lock")).toHaveCount(0);
    expect(await pointerLocked(page)).toBe(false);
    expect(await mice(page)).toEqual(ABSOLUTE_ONLY);
  });
}
