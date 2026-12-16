import { test, expect, type Page } from "@playwright/test";

import {
  callJsonRpc,
  ensureLocalAuthMode,
  skipWithoutCapability,
  skipWithoutRpc,
  storeMouseMode,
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
  launchOptions: {
    args: [
      `--unsafely-treat-insecure-origin-as-secure=${origin}`,
      "--use-fake-ui-for-media-stream",
      "--use-fake-device-for-media-stream",
    ],
  },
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
  const set = { ...ALL, audio: false, microphone: false, camera: false };
  await withDevices(page, set, async () => {
    await open(page, "/settings/usb");
    const fixes = page.getByTestId("usb-device-fixes");
    await expect(fixes).toHaveCount(0);

    await page.getByTestId("usb-device-camera").check();
    await expect(fixes).toBeVisible();
    await expect(page.getByTestId("usb-device-update")).toBeDisabled();
    await expect(page.getByTestId("usb-device-fix-camera-off")).toHaveCount(0);
    expect((await devices(page)).camera).toBe(false);

    for (const [device, name] of [
      ["absolute_mouse", "Absolute mouse"],
      ["relative_mouse", "Relative mouse"],
    ]) {
      const mouseFix = page.getByTestId(`usb-device-fix-${device}-off`);
      await expect(mouseFix).toHaveText("Turn off");
      await expect(fixes.getByRole("listitem").filter({ has: mouseFix })).toContainText(name);
    }

    const fix = page.getByTestId("usb-device-fix-mass_storage-off");
    await expect(fix).toHaveText("Turn off");
    await fix.click();
    await expect
      .poll(() => devices(page), { timeout: 30_000 })
      .toEqual({ ...set, camera: true, mass_storage: false });
    await expect(fixes).toHaveCount(0);
  });
});

test("Audio & camera lets users enable each USB input without sharing it", async ({ page }) => {
  test.setTimeout(120_000);
  const set = { ...ALL, serial_console: false, camera: false, microphone: false };
  await withDevices(page, set, async () => {
    await open(page, "/");
    const button = page.getByTestId("action-bar-host-media");
    await expect(button).toHaveAccessibleName("Audio & camera");
    await button.click();
    await expect(page.getByTestId("host-media-speaker")).toBeVisible();
    await expect(page.getByTestId("host-media-microphone-status")).toHaveText("Off");
    await expect(page.getByTestId("host-media-camera-status")).toHaveText("Off");
    expect(await devices(page)).toEqual(set);

    await page.getByTestId("host-media-camera-turn-on").click();
    await expect(page.getByTestId("host-media-camera-share")).toBeVisible({ timeout: 30_000 });
    expect(await devices(page)).toEqual({ ...set, camera: true });

    await page.getByTestId("host-media-microphone-turn-on").click();
    await expect(page.getByTestId("host-media-microphone-share")).toBeVisible({ timeout: 30_000 });
    expect(await devices(page)).toEqual({ ...set, camera: true, microphone: true });
    await expect(page.getByTestId("host-media-camera-share")).toBeVisible();
  });
});

test("the camera popover asks before changing other USB devices", async ({ page }) => {
  test.setTimeout(120_000);
  const set = { ...ALL, audio: false, microphone: false, camera: false };
  await withDevices(page, set, async () => {
    await open(page, "/");
    await page.getByTestId("action-bar-host-media").click();
    await page.getByTestId("host-media-camera-turn-on").click();
    const fix = page.getByTestId("usb-device-fix-mass_storage-off");
    await expect(fix).toBeVisible();
    expect(await devices(page)).toEqual(set);
    await fix.click();
    await expect(page.getByTestId("host-media-camera-share")).toBeVisible({ timeout: 30_000 });
    expect(await devices(page)).toEqual({ ...set, camera: true, mass_storage: false });
  });
});

test("a microphone share stops when the USB microphone turns off", async ({ page }) => {
  test.setTimeout(120_000);
  await page.addInitScript(() => {
    const tracks: MediaStreamTrack[] = [];
    Object.assign(window, { __captured: tracks });
    const capture = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
    navigator.mediaDevices.getUserMedia = async constraints => {
      const media = await capture(constraints);
      tracks.push(...media.getTracks());
      return media;
    };
  });
  const captured = () =>
    page.evaluate(() =>
      (window as unknown as { __captured: MediaStreamTrack[] }).__captured.map(t => t.readyState),
    );
  const set = { ...ALL, camera: false };
  await withDevices(page, set, async () => {
    await open(page, "/");
    await page.getByTestId("action-bar-host-media").click();
    await page.getByTestId("host-media-microphone-share").click();
    await expect(page.getByTestId("host-media-microphone-stop")).toBeVisible({ timeout: 30_000 });
    expect(await captured()).toEqual(["live"]);

    await page.getByRole("button", { name: "Settings" }).click();
    await page.getByRole("link", { name: "USB", exact: true }).click();
    await page.getByTestId("usb-device-microphone").uncheck();
    await page.getByTestId("usb-device-update").click();
    await expect
      .poll(() => devices(page), { timeout: 30_000 })
      .toEqual({ ...set, microphone: false });
    await expect.poll(captured).toEqual(["ended"]);
  });
});

test("the OS Services switch asks which USB device to turn off", async ({ page }) => {
  test.setTimeout(120_000);
  await withDevices(page, ALL, async () => {
    await open(page, "/settings/os-services");
    const toggle = page.getByTestId("os-services-enabled");
    await expect(toggle).not.toBeChecked();

    await toggle.click();
    await expect(page.getByTestId("usb-device-fixes")).toBeVisible();
    await expect(page.getByTestId("usb-device-fix-os_services-off")).toHaveCount(0);
    expect(await osServices(page)).toBe(false);

    await page.getByTestId("usb-device-fix-serial_console-off").click();
    await expect(toggle).toBeChecked({ timeout: 30_000 });
    expect(await osServices(page)).toBe(true);
    expect(await devices(page)).toEqual({ ...ALL, serial_console: false });
  });
});

test("the speaker popover turns USB audio on", async ({ page }) => {
  test.setTimeout(120_000);
  const set = { ...ALL, serial_console: false, camera: false, microphone: false, audio: false };
  await withDevices(page, set, async () => {
    await open(page, "/");
    await page.getByTestId("action-bar-host-media").click();
    await page.getByTestId("host-media-speaker-turn-on").click();
    await expect(page.getByTestId("host-media-speaker-status")).toHaveText("On", {
      timeout: 30_000,
    });
    expect(await devices(page)).toEqual({ ...set, audio: true });
  });
});

test("the USB settings turn each mouse off and on by itself", async ({ page }) => {
  test.setTimeout(180_000);
  await withDevices(page, ALL, async () => {
    await open(page, "/settings/usb");
    const update = page.getByTestId("usb-device-update");
    for (const [testId, device] of [
      ["usb-device-absolute-mouse", "absolute_mouse"],
      ["usb-device-relative-mouse", "relative_mouse"],
    ]) {
      const mouse = page.getByTestId(testId);
      await expect(async () => {
        await mouse.uncheck();
        await update.click();
        expect(await devices(page)).toEqual({ ...ALL, [device]: false });
      }).toPass({ timeout: 30_000 });
      await expect(async () => {
        await mouse.check();
        await update.click();
        expect(await devices(page)).toEqual(ALL);
      }).toPass({ timeout: 30_000 });
    }
  });
});

const modeShown = (page: Page, mode: "absolute" | "relative") =>
  expect(page.getByTestId(`mouse-mode-${mode}`)).toBeChecked();

test("the mouse settings turn on the USB mouse of the chosen mode when it is off", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const set = { ...ALL, relative_mouse: false };
  await withDevices(page, set, async () => {
    await storeMouseMode(page, "relative");
    await open(page, "/settings/input");
    await modeShown(page, "absolute");

    await page.getByTestId("mouse-mode-relative").click();
    await expect.poll(() => devices(page), { timeout: 30_000 }).toEqual(ALL);
    await modeShown(page, "relative");
  });
});

test("the mouse settings ask which USB device to turn off when the mouse of the chosen mode does not fit", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const set = { ...ALL, relative_mouse: false, audio: false, microphone: false };
  await withDevices(page, set, async () => {
    await storeMouseMode(page, "relative");
    await open(page, "/settings/input");
    await modeShown(page, "absolute");

    await page.getByTestId("mouse-mode-relative").click();
    await expect(page.getByTestId("usb-device-fixes")).toBeVisible();
    expect(await devices(page)).toEqual(set);

    await page.getByTestId("usb-device-fix-mass_storage-off").click();
    await expect
      .poll(() => devices(page), { timeout: 30_000 })
      .toEqual({ ...set, relative_mouse: true, mass_storage: false });
    await modeShown(page, "relative");
  });
});

test("a mouse mode that the user cancelled does not start when its USB mouse turns on later", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const set = { ...ALL, relative_mouse: false, audio: false, microphone: false };
  await withDevices(page, set, async () => {
    await storeMouseMode(page, "absolute");
    await open(page, "/settings/input");
    await page.getByTestId("mouse-mode-relative").click();
    await page.getByTestId("usb-device-fixes-cancel").click();
    await expect(page.getByTestId("usb-device-fixes")).toHaveCount(0);

    await callJsonRpc(
      page,
      "setUsbDevices",
      { devices: { ...set, relative_mouse: true, mass_storage: false, os_services: false } },
      30_000,
    );
    await open(page, "/settings/input");
    await modeShown(page, "absolute");
  });
});

test("a mouse mode that needs no USB change closes the question about the other mode", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const set = { ...ALL, relative_mouse: false, audio: false, microphone: false };
  await withDevices(page, set, async () => {
    await storeMouseMode(page, "absolute");
    await open(page, "/settings/input");
    await page.getByTestId("mouse-mode-relative").click();
    await expect(page.getByTestId("usb-device-fixes")).toBeVisible();

    await page.getByTestId("mouse-mode-absolute").click();
    await expect(page.getByTestId("usb-device-fixes")).toHaveCount(0);
    await modeShown(page, "absolute");
    expect(await devices(page)).toEqual(set);
  });
});

test("restoring USB defaults enables both mice, the camera and the microphone", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const set = {
    ...ALL,
    absolute_mouse: false,
    serial_console: false,
    camera: false,
    microphone: false,
  };
  await withDevices(page, set, async () => {
    await open(page, "/settings/usb");
    const preset = page.getByTestId("usb-device-preset");
    await expect(preset).toHaveAttribute("data-value", "custom");
    await page.getByTestId("usb-device-restore-default").click();
    await expect
      .poll(() => devices(page), { timeout: 30_000 })
      .toEqual({ ...ALL, serial_console: false });
    await expect(preset).toHaveAttribute("data-value", "default", { timeout: 30_000 });
  });
});
