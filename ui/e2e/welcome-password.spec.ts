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
  continueWithoutPassword,
  skipWithoutDeviceShell,
  sshExec,
  withRpcPage,
} from "./helpers";

import { registerResetCleanup } from "./helpers/reset";
import type { NetworkSettings } from "../src/hooks/stores";

registerResetCleanup();

const TEST_PASSWORD = "TestPassword123";
const WELCOME_HOSTNAME = "jetkvm-e2e-welcome";

test.describe("Welcome Password Flow Tests", { tag: "@destructive" }, () => {
  test.setTimeout(180000);
  test.describe.configure({ mode: "serial" });

  let sshKey = "";

  test.beforeAll(async ({ browser }) => {
    sshKey = (await withRpcPage(browser, page => callJsonRpc(page, "getSSHKeyState"))) as string;
  });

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

  test("the name step renames the device without a reboot or other network changes", async ({
    page,
  }) => {
    await resetDeviceToWelcome(page);
    await startWelcome(page);
    await continueWithoutPassword(page);
    const nameField = page.getByRole("textbox", { name: "Hostname" });
    await expect(nameField).toBeVisible({ timeout: 30000 });

    await callJsonRpc(page, "setSSHKeyState", { sshKey });
    await skipWithoutDeviceShell();
    const marker = () =>
      sshExec("cat /proc/sys/kernel/random/boot_id; pidof jetkvm_app jetkvm_app_debug");
    const markerBefore = await marker();
    const settingsBefore = (await callJsonRpc(page, "getNetworkSettings")) as NetworkSettings;

    const name = `jetkvm-e2e-${Date.now().toString(36)}`;
    await nameField.fill(name);
    await page.getByRole("button", { name: "Continue", exact: true }).click();

    await expect(page.getByRole("heading", { name: "Use it from anywhere" })).toBeVisible({
      timeout: 30000,
    });
    await expect(page).toHaveURL(/\/welcome\/remote$/);
    expect(await marker(), "boot id and app pid").toBe(markerBefore);
    expect((await sshExec("hostname")).trim()).toBe(name);
    expect(await callJsonRpc(page, "getNetworkSettings")).toEqual({
      ...settingsBefore,
      hostname: name,
    });
  });
});
