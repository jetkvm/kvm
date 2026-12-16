import { test, expect, type Browser, type Page } from "@playwright/test";

import type { NetbirdStatus } from "../src/hooks/stores";
import {
  callJsonRpc,
  ensureNoPasswordViaAPI,
  ensureRpcReady,
  rebootDeviceViaSSH,
  skipWithoutDeviceShell,
  sshExec,
  waitForWebRTCReady,
} from "./helpers";

const MANAGEMENT_URL = process.env.NETBIRD_MANAGEMENT_URL ?? "";
const SETUP_KEY = process.env.NETBIRD_SETUP_KEY ?? "";

let changedNetbird = false;

test.describe.configure({ mode: "serial" });

async function openNetbirdSettings(page: Page) {
  await ensureRpcReady(page, { navigateFirst: true });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("link", { name: "Remote access", exact: true }).click();
  await page.getByRole("link", { name: "NetBird", exact: true }).click();
  await expect(page.getByRole("heading", { name: "NetBird", exact: true, level: 1 })).toBeVisible({
    timeout: 20_000,
  });
}

function netbirdBadge(page: Page, text: string) {
  return page
    .getByRole("heading", { name: "NetBird", exact: true, level: 1 })
    .locator("xpath=ancestor::header")
    .getByText(text, { exact: true });
}

async function netbirdStatus(page: Page) {
  return (await callJsonRpc(page, "getNetbirdStatus")) as NetbirdStatus;
}

async function netbirdInterface() {
  return (await sshExec("ip -4 addr show dev wt0", true)).trim();
}

async function useOnlyRemoteAddress(page: Page, address: string) {
  await page.addInitScript(allowed => {
    const addCandidate: (
      this: RTCPeerConnection,
      candidate?: RTCIceCandidateInit | null,
    ) => Promise<void> = RTCPeerConnection.prototype.addIceCandidate;
    RTCPeerConnection.prototype.addIceCandidate = async function (
      this: RTCPeerConnection,
      candidate?: RTCIceCandidateInit | null,
    ) {
      const line = candidate?.candidate;
      if (line && !line.includes(` ${allowed} `)) return;
      await addCandidate.call(this, candidate);
    };
  }, address);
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
  await skipWithoutDeviceShell();
  await ensureRpcReady(page, { navigateFirst: true });
  changedNetbird = true;
  await callJsonRpc(page, "setNetbirdEnabled", { enabled: true }, 30_000);
  await callJsonRpc(page, "logoutNetbird", {}, 60_000);
  await callJsonRpc(page, "setNetbirdEnabled", { enabled: false }, 30_000);
  await callJsonRpc(page, "setNetbirdManagementURL", { managementURL: MANAGEMENT_URL }, 60_000);
});

test.afterAll(async ({ browser }) => {
  if (!changedNetbird) return;
  test.setTimeout(120_000);
  await withPage(browser, process.env.JETKVM_URL!, async page => {
    await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
    if ((await netbirdStatus(page)).enabled) {
      await callJsonRpc(page, "logoutNetbird", {}, 60_000);
      await callJsonRpc(page, "setNetbirdEnabled", { enabled: false }, 30_000);
    }
    await callJsonRpc(page, "setNetbirdManagementURL", { managementURL: "" }, 60_000);
  });
});

test("enabling NetBird asks for a login and gives a login link", async ({ page }) => {
  test.setTimeout(180_000);
  await openNetbirdSettings(page);
  const toggle = page.getByRole("switch", { name: "Enable NetBird" });
  await expect(toggle).not.toBeChecked();

  await toggle.click();
  await expect(netbirdBadge(page, "Needs login")).toBeVisible({ timeout: 30_000 });

  await page.getByRole("link", { name: "Remote access", exact: true }).last().click();
  const connections = page.getByRole("region", { name: "Your connections" });
  const netbird = connections.getByRole("link", { name: "NetBird" });
  await expect(netbird).toContainText("Needs login");
  await netbird.click();

  await page.getByRole("button", { name: /^Log in to NetBird/ }).click();
  const loginLink = page.getByRole("link", { name: /^Waiting for confirmation/ });
  await expect(loginLink).toHaveAttribute("href", /^https?:\/\//, { timeout: 60_000 });
  const { loginCode } = await netbirdStatus(page);
  expect(loginCode).toBeTruthy();
  await expect(loginLink).toContainText(loginCode!);

  await toggle.click();
  await expect(toggle).not.toBeChecked({ timeout: 30_000 });
  await expect(loginLink).toBeHidden();
});

test("welcome enables NetBird and shows the device login link and code", async ({ page }) => {
  test.setTimeout(120_000);
  await page.goto("/welcome/remote");
  await page.getByTestId("welcome-netbird").click();
  const startLogin = page.getByRole("button", { name: /^Log in to NetBird/ });
  await expect(startLogin).toBeEnabled({ timeout: 30_000 });
  expect((await netbirdStatus(page)).loginURL).toBeFalsy();
  await startLogin.click();

  const login = page.getByRole("link", { name: /^Log in to NetBird/ });
  await expect(login).toBeVisible({ timeout: 60_000 });
  const { enabled, loginURL, loginCode } = await netbirdStatus(page);
  expect(enabled).toBe(true);
  expect(loginURL).toMatch(/^https?:\/\//);
  expect(loginCode).toBeTruthy();
  await expect(login).toHaveAttribute("href", loginURL!);
  await expect(login).toContainText(loginCode!);
});

test("a setup key joins the network, and the UI and WebRTC work over the NetBird address", async ({
  page,
  browser,
}) => {
  test.setTimeout(360_000);
  test.skip(!SETUP_KEY, "set NETBIRD_SETUP_KEY (and NETBIRD_MANAGEMENT_URL for your own server)");

  await openNetbirdSettings(page);
  await page.getByRole("switch", { name: "Enable NetBird" }).click();
  await page.getByRole("button", { name: "Use a setup key" }).click();

  await page.getByLabel("Setup key").fill("00000000-0000-0000-0000-000000000000");
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(page.getByText(/^Failed to update NetBird: /)).toBeVisible({ timeout: 60_000 });

  await page.getByLabel("Setup key").fill(SETUP_KEY);
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(netbirdBadge(page, "Connected")).toBeVisible({ timeout: 90_000 });

  const { ipv4 } = await netbirdStatus(page);
  expect(ipv4).toMatch(/^100\./);
  await expect(page.getByText(ipv4!, { exact: true })).toBeVisible();
  expect(await netbirdInterface()).toContain(`inet ${ipv4}/`);

  await rebootDeviceViaSSH();
  await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
  await expect
    .poll(async () => (await netbirdStatus(page)).state, { timeout: 90_000 })
    .toBe("connected");
  expect((await netbirdStatus(page)).ipv4).toBe(ipv4);
  await page.close();

  await withPage(browser, `http://${ipv4}`, async peerPage => {
    await useOnlyRemoteAddress(peerPage, ipv4!);
    await ensureRpcReady(peerPage, { navigateFirst: true, timeoutMs: 90_000 });
    await waitForWebRTCReady(peerPage);
    const usedAddress = await peerPage.evaluate(async () => {
      const stats = await window.__kvmTestHooks!._getPeerConnection!()!.getStats();
      const transport = [...stats.values()].find(
        report => report.type === "transport" && report.selectedCandidatePairId,
      );
      const pair = stats.get(transport?.selectedCandidatePairId);
      return stats.get(pair?.remoteCandidateId)?.address as string | undefined;
    });
    expect(usedAddress).toBe(ipv4);
    expect(await callJsonRpc(peerPage, "getLocalAccess")).toMatchObject({ remoteSession: true });
  });

  await withPage(browser, process.env.JETKVM_URL!, async lanPage => {
    await openNetbirdSettings(lanPage);
    await lanPage.getByRole("button", { name: "Log out", exact: true }).click();
    await expect(netbirdBadge(lanPage, "Needs login")).toBeVisible({ timeout: 60_000 });
    expect(await netbirdInterface()).toBe("");
  });
});
