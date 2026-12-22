import { test, expect, type Page } from "@playwright/test";

import {
  ensureLocalAuthMode,
  openAccessSettings,
  enablePasswordFromSettings,
  changePasswordFromSettings,
  disablePasswordFromSettings,
  ensureRpcReady,
  getKeysDownState,
  HID_KEY,
  loginLocal,
  sendKeypress,
  waitForLocalAuthPage,
} from "./helpers";

const TEST_PASSWORD = "TestPassword123";
const NEW_PASSWORD = "NewPassword456";
let originalPassword: string | undefined;
let capturedAuth = false;

async function loginAndOpenSettings(page: Page, password: string) {
  await page.goto("/");
  await waitForLocalAuthPage(page);
  if (page.url().includes("/login")) {
    await loginLocal(page, password);
  }
  await openAccessSettings(page);
}

test.describe("Settings Local Auth Tests", () => {
  test.setTimeout(180000);
  test.describe.configure({ mode: "serial" });

  test.beforeAll(async ({ browser }) => {
    const context = await browser.newContext({ baseURL: process.env.JETKVM_URL });
    const page = await context.newPage();
    try {
      const device = await page.request.get("/device");
      if (device.status() === 401) {
        originalPassword = process.env.JETKVM_PASSWORD;
        if (!originalPassword)
          throw new Error(
            "Set JETKVM_PASSWORD to preserve the existing password during auth tests",
          );
      } else {
        expect(device.ok()).toBe(true);
        expect((await device.json()).authMode).toBe("noPassword");
      }
      capturedAuth = true;
      await ensureLocalAuthMode(page, { mode: "noPassword" });
    } finally {
      await page.close();
      await context.close();
    }
  });

  test.afterAll(async ({ browser }) => {
    if (!capturedAuth) return;
    const page = await browser.newPage({ baseURL: process.env.JETKVM_URL });
    try {
      await ensureLocalAuthMode(
        page,
        originalPassword
          ? { mode: "password", password: originalPassword }
          : { mode: "noPassword" },
      );
    } finally {
      await page.close();
    }
  });

  test("password minimum length validation in settings create modal", async ({ page }) => {
    await openAccessSettings(page);
    await enablePasswordFromSettings(page, "short", "short", false);

    await expect(page.getByRole("alert").filter({ hasText: /at least 8 characters/i })).toBeVisible(
      {
        timeout: 5000,
      },
    );
  });

  test("create password from settings when in noPassword mode", async ({ page }) => {
    await openAccessSettings(page);
    await enablePasswordFromSettings(page, TEST_PASSWORD);

    const disableButton = page.getByRole("button").filter({ hasText: /Remove password/i });
    await expect(disableButton).toBeVisible({ timeout: 5000 });
  });

  test("a key held before the account menu opens is released on the target computer", async ({
    page,
  }) => {
    await page.goto("/");
    await waitForLocalAuthPage(page);
    await loginLocal(page, TEST_PASSWORD);
    await ensureRpcReady(page);
    const modifier = async () => (await getKeysDownState(page))?.modifier;
    const menu = page.getByRole("menu", { name: "Account" });

    try {
      await page.keyboard.down("Shift");
      await expect.poll(modifier, { timeout: 5000 }).toBe(0x02);

      await page.getByRole("button", { name: "Account" }).click();
      await expect(menu).toBeFocused();
      await page.keyboard.down("Shift");
      await page.keyboard.up("Shift");
      await expect.poll(modifier, { timeout: 5000 }).toBe(0);

      await page.keyboard.press("Escape");
      await expect(menu).toBeHidden();
    } finally {
      await sendKeypress(page, HID_KEY.LEFT_SHIFT, false).catch(() => undefined);
    }
  });

  test("password minimum length validation in settings update modal", async ({ page }) => {
    await loginAndOpenSettings(page, TEST_PASSWORD);
    await changePasswordFromSettings(page, TEST_PASSWORD, "short", "short", false);

    await expect(page.getByRole("alert").filter({ hasText: /at least 8 characters/i })).toBeVisible(
      {
        timeout: 5000,
      },
    );
  });

  test("update password from settings", async ({ page }) => {
    await loginAndOpenSettings(page, TEST_PASSWORD);
    await changePasswordFromSettings(page, TEST_PASSWORD, NEW_PASSWORD);

    expect(page.url()).toContain("/settings/access");
  });

  test("delete password from settings", async ({ page }) => {
    await loginAndOpenSettings(page, NEW_PASSWORD);
    await disablePasswordFromSettings(page, NEW_PASSWORD);

    const enableButton = page.getByRole("button").filter({ hasText: /Set password/i });
    await expect(enableButton).toBeVisible({ timeout: 5000 });
  });
});
