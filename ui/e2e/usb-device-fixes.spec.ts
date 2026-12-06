import { test, expect, type Page } from "@playwright/test";

import {
  callJsonRpc,
  ensureLocalAuthMode,
  skipWithoutCapability,
  skipWithoutRpc,
  waitForWebRTCReady,
} from "./helpers";

type Devices = Record<string, boolean>;

const origin = process.env.JETKVM_URL ? new URL(process.env.JETKVM_URL).origin : "";

const ALL: Devices = {
  keyboard: true,
  absolute_mouse: true,
  relative_mouse: true,
  mass_storage: true,
  serial_console: true,
  audio: true,
  camera: true,
  microphone: true,
};

test.use({
  channel: "chromium",
  launchOptions: { args: [`--unsafely-treat-insecure-origin-as-secure=${origin}`] },
});

test.describe.configure({ mode: "serial" });

async function open(page: Page, path: string) {
  await page.goto(path);
  await page.waitForLoadState("networkidle");
  await waitForWebRTCReady(page);
}

async function devices(page: Page) {
  return (await callJsonRpc(page, "getUsbDevices")) as Devices;
}

async function osServices(page: Page) {
  const settings = (await callJsonRpc(page, "getOsServicesSettings")) as { enabled: boolean };
  return settings.enabled;
}

async function withDevices(page: Page, set: Devices, run: () => Promise<void>) {
  await page.goto("/");
  await page.waitForLoadState("networkidle");
  await ensureLocalAuthMode(page, { mode: "noPassword" });
  await waitForWebRTCReady(page);
  await skipWithoutRpc(page, "checkUsbDevices", "USB device check");
  await skipWithoutCapability(page, "os_services");
  const original = { ...(await devices(page)), os_services: await osServices(page) };
  const audio = (await callJsonRpc(page, "getAudioConfig")) as { enabled: boolean };
  try {
    await callJsonRpc(page, "setUsbDevices", { devices: { ...set, os_services: false } }, 30_000);
    await run();
  } finally {
    await callJsonRpc(page, "setUsbDevices", { devices: original }, 30_000);
    await callJsonRpc(page, "setAudioConfig", { params: audio }, 30_000);
  }
}

test("the USB settings name the changes that make room for one more device", async ({ page }) => {
  test.setTimeout(120_000);
  await withDevices(page, { ...ALL, serial_console: false }, async () => {
    await open(page, "/settings/hardware");
    const fixes = page.getByTestId("usb-device-fixes");
    await expect(fixes).toHaveCount(0);

    await page.getByTestId("usb-device-serial-console").check();
    await expect(fixes).toBeVisible();
    await expect(page.getByTestId("usb-device-update")).toBeDisabled();
    await expect(page.getByTestId("usb-device-fix-serial_console-off")).toHaveCount(0);
    expect((await devices(page)).serial_console).toBe(false);

    await page.getByTestId("usb-device-fix-mass_storage-off").click();
    await expect
      .poll(() => devices(page), { timeout: 30_000 })
      .toEqual({ ...ALL, mass_storage: false });
    await expect(fixes).toHaveCount(0);
  });
});

test("the camera popover turns the USB camera on after the user picks a device to turn off", async ({
  page,
}) => {
  test.setTimeout(120_000);
  await withDevices(page, { ...ALL, camera: false }, async () => {
    await open(page, "/");
    await page.getByTestId("action-bar-host-media").click();
    await expect(page.getByTestId("host-media-camera-status")).toHaveText("Off");
    await page.getByTestId("host-media-camera-turn-on").click();
    await expect(page.getByTestId("usb-device-fixes")).toContainText("USB serial console");
    expect((await devices(page)).camera).toBe(false);

    const fix = page.getByTestId("usb-device-fix-serial_console-off");
    await expect(fix).toHaveText("Turn off");
    await fix.click();
    await expect(page.getByTestId("host-media-camera-share")).toBeVisible({ timeout: 30_000 });
    expect(await devices(page)).toEqual({ ...ALL, serial_console: false });
  });
});

test("the microphone popover turns the USB microphone on at once when it fits", async ({
  page,
}) => {
  test.setTimeout(120_000);
  await withDevices(page, { ...ALL, serial_console: false, microphone: false }, async () => {
    await open(page, "/");
    await page.getByTestId("action-bar-host-media").click();
    await page.getByTestId("host-media-microphone-turn-on").click();
    await expect(page.getByTestId("host-media-microphone-share")).toBeVisible({ timeout: 30_000 });
    await expect(page.getByTestId("usb-device-fixes")).toHaveCount(0);
    expect(await devices(page)).toEqual({ ...ALL, serial_console: false });
  });
});

test("the OS Services switch asks which USB device to turn off", async ({ page }) => {
  test.setTimeout(120_000);
  await withDevices(page, { ...ALL, serial_console: false }, async () => {
    await open(page, "/settings/os-services");
    const toggle = page.getByTestId("os-services-enabled");
    await expect(toggle).not.toBeChecked();

    await toggle.click();
    await expect(page.getByTestId("usb-device-fixes")).toBeVisible();
    await expect(page.getByTestId("usb-device-fix-os_services-off")).toHaveCount(0);
    expect(await osServices(page)).toBe(false);

    await page.getByTestId("usb-device-fix-microphone-off").click();
    await expect(toggle).toBeChecked({ timeout: 30_000 });
    expect(await osServices(page)).toBe(true);
    expect(await devices(page)).toEqual({ ...ALL, serial_console: false, microphone: false });
  });
});

test("the speaker popover turns USB audio on", async ({ page }) => {
  test.setTimeout(120_000);
  const set = { ...ALL, serial_console: false, camera: false, microphone: false, audio: false };
  await withDevices(page, set, async () => {
    await open(page, "/");
    await page.getByTestId("action-bar-host-media").click();
    await page.getByTestId("host-media-speaker-turn-on").click();
    await expect(page.getByTestId("host-media-popover")).toHaveCount(0, { timeout: 30_000 });
    await page.waitForLoadState("networkidle");
    await waitForWebRTCReady(page);
    await page.getByTestId("action-bar-host-media").click();
    await expect(page.getByTestId("host-media-speaker-status")).toHaveText("On");
    expect(await devices(page)).toEqual({ ...set, audio: true });
  });
});
