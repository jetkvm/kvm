import { test, expect, type Browser, type Page } from "@playwright/test";

import type { VncState } from "../src/hooks/stores";
import { callJsonRpc, ensureNoPasswordViaAPI, ensureRpcReady } from "./helpers";

const VNC_PASSWORD = "e2evnc12";
const TIGHT_JPEG_ENCODINGS = [7, -24, -223];

interface Viewer {
  stats: () => {
    connected: boolean;
    frames: number;
    encoding: string | null;
    error: string | null;
  };
  close: () => Promise<void>;
}

let changedVnc = false;

test.describe.configure({ mode: "serial" });

async function connectViewer(password: string): Promise<Viewer> {
  const module: {
    connectViewer: (options: {
      host: string;
      port: number;
      password: string;
      encodings: number[];
    }) => Promise<Viewer>;
  } = await import("../../tools/combined_load/runner/vnc.mjs");
  return module.connectViewer({
    host: new URL(process.env.JETKVM_URL!).hostname.replace(/^\[|\]$/g, ""),
    port: 5900,
    password,
    encodings: TIGHT_JPEG_ENCODINGS,
  });
}

async function vncState(page: Page) {
  return (await callJsonRpc(page, "getVNCState")) as VncState;
}

async function openVncSettings(page: Page) {
  await ensureRpcReady(page, { navigateFirst: true });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("link", { name: "Remote access", exact: true }).click();
  await page.getByRole("link", { name: "VNC", exact: true }).click();
  await expect(page.getByRole("heading", { name: "VNC", exact: true, level: 1 })).toBeVisible({
    timeout: 20_000,
  });
}

async function withPage(browser: Browser, baseURL: string, fn: (page: Page) => Promise<void>) {
  const context = await browser.newContext({ baseURL });
  const page = await context.newPage();
  try {
    await fn(page);
  } finally {
    await context.close();
  }
}

test.beforeEach(async ({ page }) => {
  await ensureNoPasswordViaAPI();
  await ensureRpcReady(page, { navigateFirst: true });
  if (!changedVnc) {
    test.skip(
      (await vncState(page)).vncPassword,
      "the JetKVM has a VNC password that this suite cannot put back; remove it first",
    );
  }
  changedVnc = true;
  await callJsonRpc(page, "setVNCEnabled", { enabled: false });
  await callJsonRpc(page, "setVNCPassword", { password: "" });
});

test.afterAll(async ({ browser }) => {
  if (!changedVnc) return;
  await withPage(browser, process.env.JETKVM_URL!, async page => {
    await ensureRpcReady(page, { navigateFirst: true });
    await callJsonRpc(page, "setVNCEnabled", { enabled: false });
    await callJsonRpc(page, "setVNCPassword", { password: "" });
  });
});

test("VNC cannot be turned on before a password is set", async ({ page }) => {
  await openVncSettings(page);
  const toggle = page.getByRole("switch", { name: "Enable VNC" });
  await expect(toggle).toBeDisabled();
  await expect(page.getByText("Needs a password")).toBeVisible();
  await expect(
    callJsonRpc(page, "setVNCEnabled", { enabled: true }),
    "the device refuses too, not only the page",
  ).rejects.toThrow(/password/i);
  await expect(connectViewer(VNC_PASSWORD)).rejects.toThrow();

  await page.getByTestId("vnc-set-password").click();
  await page.getByLabel(/VNC password/).fill(VNC_PASSWORD);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await expect(toggle).toBeEnabled();
  await toggle.click();
  await expect(toggle).toBeChecked();
  expect((await vncState(page)).enabled).toBe(true);
  await expect(page.getByText(`${new URL(process.env.JETKVM_URL!).hostname}:5900`)).toBeVisible();
});

test("the device password button opens the form that sets a device password", async ({ page }) => {
  await openVncSettings(page);
  await page.getByTestId("vnc-set-device-password").click();
  await expect(page.getByLabel("New password", { exact: true })).toBeVisible();
});

test("a viewer signs in with the VNC password, gets the picture, and shows in the list", async ({
  page,
}) => {
  await callJsonRpc(page, "setVNCPassword", { password: VNC_PASSWORD });
  await callJsonRpc(page, "setVNCEnabled", { enabled: true });
  await openVncSettings(page);

  const viewer = await connectViewer(VNC_PASSWORD);
  try {
    await expect.poll(() => viewer.stats().frames, { timeout: 20_000 }).toBeGreaterThan(0);
    expect(viewer.stats().encoding).toBe("jpeg");
    const viewers = page.getByRole("region", { name: "Viewers" });
    await expect(viewers).toContainText("JPEG · Not encrypted");
    await expect(viewers).toContainText("1 / 4");
    await expect(page.getByText("In use", { exact: true })).toBeVisible();
  } finally {
    await viewer.close();
  }
  await expect(page.getByRole("region", { name: "Viewers" })).toBeHidden();
  await expect(page.getByText("In use", { exact: true })).toBeHidden();
});

test("removing the only password turns VNC off and closes the port", async ({ page }) => {
  await callJsonRpc(page, "setVNCPassword", { password: VNC_PASSWORD });
  await callJsonRpc(page, "setVNCEnabled", { enabled: true });
  await openVncSettings(page);

  await page
    .getByRole("button")
    .filter({ hasText: /^Remove$/ })
    .click();
  await expect(page.getByRole("switch", { name: "Enable VNC" })).not.toBeChecked();
  await expect(page.getByRole("switch", { name: "Enable VNC" })).toBeDisabled();
  expect((await vncState(page)).enabled).toBe(false);
  await expect(connectViewer(VNC_PASSWORD)).rejects.toThrow();
});
