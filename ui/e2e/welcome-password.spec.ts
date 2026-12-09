import { test, expect } from "@playwright/test";

import {
  resetDeviceToWelcome,
  startWelcome,
  submitWelcomePassword,
  finishWelcome,
  loginLocal,
  logout,
  ensureLocalAuthMode,
  ensureRpcReady,
  callJsonRpc,
} from "./helpers";

import { registerResetCleanup } from "./helpers/reset";

registerResetCleanup();

const TEST_PASSWORD = "TestPassword123";
const WELCOME_HOSTNAME = "jetkvm-e2e-welcome";

test.describe("Welcome Password Flow Tests", { tag: "@destructive" }, () => {
  test.setTimeout(180000);
  test.describe.configure({ mode: "serial" });

  // Validation runs first: RPC-resets into welcome mode, submits invalid
  // password, device stays in onboarding. The next test reuses that state
  // and skips a full RPC reset + reboot cycle (~15-20s saved).

  test("password minimum length validation during welcome", async ({ page }) => {
    await resetDeviceToWelcome(page);
    await startWelcome(page);
    await submitWelcomePassword(page, "short", false);

    const errorMessage = page.locator(".text-danger-ink").first();
    await expect(errorMessage).toBeVisible({ timeout: 5000 });
    const errorText = await errorMessage.textContent();
    expect(errorText).toMatch(/at least 8 characters/i);

    expect(page.url()).toContain("/welcome/password");
  });

  test("welcome flow with password setup and login", async ({ page }) => {
    await resetDeviceToWelcome(page);
    await startWelcome(page);
    await submitWelcomePassword(page, TEST_PASSWORD);
    await finishWelcome(page, WELCOME_HOSTNAME);

    await ensureRpcReady(page);
    const network = (await callJsonRpc(page, "getNetworkSettings")) as { hostname: string };
    expect(network.hostname).toBe(WELCOME_HOSTNAME);

    await logout(page);

    await page.goto("/");
    await page.waitForURL("**/login-local", { timeout: 15000 });

    await loginLocal(page, TEST_PASSWORD);
    expect(page.url()).not.toContain("/login");

    await logout(page);
    await page.goto("/login-local");

    expect(page.url()).toContain("/login-local");
    await expect(page.locator('input[name="password"]')).toBeVisible({ timeout: 5000 });
  });

  test("reset accepts a password left by the password-change tests", async ({ page }) => {
    await ensureLocalAuthMode(page, { mode: "password", password: "NewPassword456" });
    await logout(page);
    await resetDeviceToWelcome(page);
    await expect(page).toHaveURL(/\/welcome$/);
  });
});
