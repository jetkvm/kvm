import { test, expect } from "@playwright/test";
import type { Page } from "@playwright/test";

import {
  callJsonRpc,
  dismissSessionTakeoverDialog,
  ensureLocalAuthMode,
  skipWithoutDeviceShell,
  sshExec,
  waitForWebRTCReady,
} from "./helpers";

const BACKLIGHT_PATH = "/sys/class/backlight/backlight/brightness";
const BRIGHTNESS = 64;
const HOUR = 3600;

interface DisplayWindow {
  enabled: boolean;
  start: string;
  end: string;
}

interface DisplaySchedule {
  dim: DisplayWindow;
  off: DisplayWindow;
  timezone: string;
}

async function backlightLevel(): Promise<number> {
  return Number.parseInt((await sshExec(`cat ${BACKLIGHT_PATH}`)).trim(), 10);
}

async function deviceClock(): Promise<number> {
  return Number.parseInt((await sshExec("date -u +%s")).trim(), 10);
}

function timeOfDay(epochSeconds: number): string {
  return new Date(epochSeconds * 1000).toISOString().slice(11, 16);
}

function windowFrom(now: number, startOffset: number, endOffset: number): DisplayWindow {
  return {
    enabled: true,
    start: timeOfDay(now + startOffset),
    end: timeOfDay(now + endOffset),
  };
}

async function openSession(page: Page): Promise<void> {
  await page.goto("/");
  await page.waitForLoadState("networkidle");
  await ensureLocalAuthMode(page, { mode: "noPassword" });
  await dismissSessionTakeoverDialog(page);
  await waitForWebRTCReady(page);
}

test.beforeEach(async () => {
  await skipWithoutDeviceShell();
});

test.describe("Display schedule", () => {
  test.setTimeout(120_000);

  test("the backlight follows the dim and off windows, and a new session does not wake it @ssh", async ({
    page,
  }) => {
    await openSession(page);

    const originalBacklight = (await callJsonRpc(page, "getBacklightSettings")) as Record<
      string,
      unknown
    >;
    const originalSchedule = (await callJsonRpc(page, "getDisplaySchedule")) as DisplaySchedule;
    const setSchedule = (dim: DisplayWindow, off: DisplayWindow) =>
      callJsonRpc(page, "setDisplaySchedule", { params: { dim, off, timezone: "UTC" } });

    try {
      const now = await deviceClock();
      const around = windowFrom(now, -HOUR, HOUR);
      const later = windowFrom(now, 2 * HOUR, 4 * HOUR);
      const notSet = { ...later, enabled: false };

      await callJsonRpc(page, "setBacklightSettings", {
        params: { max_brightness: BRIGHTNESS, dim_after: 0, off_after: 0 },
      });
      await setSchedule(notSet, around);
      expect(await backlightLevel(), "a settings change lights the display").toBe(BRIGHTNESS);

      await expect
        .poll(backlightLevel, {
          message: "the off window turns the display off after the 30 s of a settings change",
          timeout: 45_000,
          intervals: [2_000],
        })
        .toBe(0);

      await openSession(page);
      await page.waitForTimeout(3_000);
      expect(await backlightLevel(), "a new session in the off window").toBe(0);

      await setSchedule(around, notSet);
      await expect
        .poll(backlightLevel, { message: "the dim window", timeout: 10_000 })
        .toBe(BRIGHTNESS / 2);

      await setSchedule(around, around);
      await expect.poll(backlightLevel, { message: "both windows", timeout: 10_000 }).toBe(0);

      await setSchedule(later, later);
      await expect
        .poll(backlightLevel, { message: "windows at another time of day", timeout: 10_000 })
        .toBe(BRIGHTNESS);
    } finally {
      await callJsonRpc(page, "setDisplaySchedule", { params: originalSchedule }).catch(() => {});
      await callJsonRpc(page, "setBacklightSettings", { params: originalBacklight }).catch(
        () => {},
      );
    }
  });
});
