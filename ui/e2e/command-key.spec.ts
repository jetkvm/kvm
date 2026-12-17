import { test, expect, type Page } from "@playwright/test";

import {
  ensureLocalAuthMode,
  getKeysDownState,
  waitForVideoDimensions,
  waitForWebRTCReady,
} from "./helpers";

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
  expect(await heldModifiers(page), "Command should outlast the shortcut").toBe(META_LEFT);

  await page.keyboard.up("MetaLeft");
  await expect.poll(() => heldModifiers(page), { message: "Command should be released" }).toBe(0);
});

// the OCR overlay ignores keyups, so the keys of its own shortcut stayed held
test("the OCR shortcut leaves no modifier held", async ({ page }) => {
  const overlay = page.getByText("Drag to select text");
  await page.keyboard.down("MetaLeft");
  await page.keyboard.down("ShiftLeft");
  await page.keyboard.press("KeyO");
  await expect(overlay).toBeVisible();
  await page.keyboard.up("ShiftLeft");
  await page.keyboard.up("MetaLeft");
  await page.keyboard.press("Escape");
  await expect(overlay).toBeHidden();

  await expect.poll(() => heldModifiers(page), { message: "modifiers should be released" }).toBe(0);
});
