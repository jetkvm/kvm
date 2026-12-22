import { test, expect, type Page } from "@playwright/test";

import {
  ensureLocalAuthMode,
  getKeysDownState,
  waitForVideoDimensions,
  waitForWebRTCReady,
} from "./helpers";

const SHIFT_LEFT = 0x02;
const META_LEFT = 0x08;

const heldModifiers = async (page: Page) => (await getKeysDownState(page))?.modifier;

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "platform", { get: () => "MacIntel" });
  });
  await ensureLocalAuthMode(page, { mode: "noPassword" });
  await waitForWebRTCReady(page);
  await waitForVideoDimensions(page);
});

// a forced release after 100 ms turned a held Command+C into a plain "c" (#820)
test("left Command stays held on macOS until it is released", async ({ page }) => {
  await page.keyboard.down("MetaLeft");
  await page.waitForTimeout(300);
  expect(await heldModifiers(page), "Command should still be held").toBe(META_LEFT);

  await page.keyboard.press("KeyC");
  await page.waitForTimeout(100);
  expect(await heldModifiers(page), "Command should outlast the shortcut").toBe(META_LEFT);

  await page.keyboard.up("MetaLeft");
  await expect.poll(() => heldModifiers(page), { message: "Command should be released" }).toBe(0);
});

// the OCR overlay ignores keyups, so the keys of its own shortcut stayed held
test("opening the OCR overlay releases held keys", async ({ page }) => {
  await page.keyboard.down("MetaLeft");
  await page.keyboard.down("ShiftLeft");
  await expect.poll(() => heldModifiers(page)).toBe(META_LEFT | SHIFT_LEFT);
  await page.keyboard.press("KeyO");
  await expect(page.getByText("Drag to select text")).toBeVisible();

  await expect.poll(() => heldModifiers(page), { message: "modifiers should be released" }).toBe(0);
});

// macOS can swallow the keyup of a system shortcut such as Cmd+Shift+4
test("the next event without Command releases it after a lost keyup", async ({ page }) => {
  const video = page.locator("video").first();

  await page.keyboard.down("MetaLeft");
  await expect.poll(() => heldModifiers(page)).toBe(META_LEFT);
  await video.dispatchEvent("pointermove");
  await expect.poll(() => heldModifiers(page), { message: "pointermove should release" }).toBe(0);

  await page.keyboard.down("MetaLeft");
  await expect.poll(() => heldModifiers(page)).toBe(META_LEFT);
  await video.dispatchEvent("keydown", { code: "ShiftLeft", key: "Shift", shiftKey: true });
  await expect
    .poll(() => heldModifiers(page), { message: "keydown should release" })
    .toBe(SHIFT_LEFT);

  await video.dispatchEvent("keyup", { code: "ShiftLeft", key: "Shift" });
  await expect.poll(() => heldModifiers(page)).toBe(0);
});

// local UI that takes the focus keeps the keyup from the video
for (const { name, button, width } of [
  { name: "paste panel", button: "Paste text", width: 1280 },
  { name: "stats sheet", button: "Connection", width: 800 },
]) {
  test(`left Command is released inside the ${name}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 720 });
    await page.keyboard.down("MetaLeft");
    await expect.poll(() => heldModifiers(page)).toBe(META_LEFT);
    await page.getByRole("button", { name: button, exact: true }).first().click();
    await expect(page.locator("[role=dialog]:focus-within")).toBeVisible();
    await page.keyboard.up("MetaLeft");

    await expect.poll(() => heldModifiers(page), { message: "Command should be released" }).toBe(0);
  });
}
