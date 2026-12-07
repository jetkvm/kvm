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
let originalOsServices = false;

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

async function lockPointer(page: Page) {
  await page.getByTestId("pointer-lock").click();
  await expect.poll(() => pointerLocked(page)).toBe(true);
  await expect(page.getByTestId("pointer-lock")).toHaveCount(0);
}

async function unlockPointer(page: Page) {
  await page.evaluate(() => document.exitPointerLock());
  await expect.poll(() => pointerLocked(page)).toBe(false);
}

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
    originalOsServices = (
      (await callJsonRpc(page, "getOsServicesSettings")) as { enabled: boolean }
    ).enabled;
    await configureTestUSB(page, originalHardware);
    const devices = (await callJsonRpc(page, "getUsbDevices")) as Record<string, boolean>;
    await callJsonRpc(
      page,
      "setUsbDevices",
      { devices: { ...devices, os_services: false } },
      30_000,
    );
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
    if (originalOsServices) {
      await callJsonRpc(
        page,
        "setUsbDevices",
        { devices: { ...originalHardware.devices, os_services: true } },
        30_000,
      );
    }
  } finally {
    await page.close();
  }
});

test("pointer lock from absolute mode gives the target computer the relative mouse until the unlock", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await openSession(page, ABSOLUTE);

  await lockPointer(page);
  await agent!.waitForInputDevices(["keyboard", "relative_mouse"], 30_000);
  expect(await mice(page)).toEqual(RELATIVE);
  await pointerMoveReachesTarget(page, "mouse_move_rel");

  await unlockPointer(page);
  await agent!.waitForInputDevices(["keyboard", "absolute_mouse"], 30_000);
  expect(await mice(page)).toEqual(ABSOLUTE);
  await expect(page.getByTestId("pointer-lock")).toBeVisible();
  await pointerMoveReachesTarget(page, "mouse_move_abs");
});

test("pointer lock from relative mode keeps the relative mouse after the unlock", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await openSession(page, RELATIVE);

  await lockPointer(page);
  await pointerMoveReachesTarget(page, "mouse_move_rel");

  await unlockPointer(page);
  await expect(page.getByTestId("pointer-lock")).toBeVisible();
  await pointerMoveReachesTarget(page, "mouse_move_rel");
  expect(await mice(page)).toEqual(RELATIVE);
});

test("a page reload during pointer lock brings the absolute mouse back", async ({ page }) => {
  test.setTimeout(180_000);
  await openSession(page, ABSOLUTE);

  await lockPointer(page);
  await agent!.waitForInputDevices(["keyboard", "relative_mouse"], 30_000);

  await page.reload({ waitUntil: "networkidle" });
  await waitForWebRTCReady(page);
  await agent!.waitForInputDevices(["keyboard", "absolute_mouse"], 30_000);
  expect(await mice(page)).toEqual(ABSOLUTE);
});
