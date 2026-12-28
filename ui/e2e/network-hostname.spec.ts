import { isIPv4 } from "node:net";

import { test, expect } from "@playwright/test";

import type { NetworkSettings } from "../src/hooks/stores";
import {
  callJsonRpc,
  ensureNoPasswordViaAPI,
  ensureRpcReady,
  getDeviceHost,
  skipWithoutDeviceShell,
  sshExec,
} from "./helpers";

let restore: { settings: NetworkSettings; systemHostname: string } | undefined;

const readSystemHostname = async () => (await sshExec("hostname")).trim();
const readBootAndApp = async () =>
  (await sshExec("cat /proc/sys/kernel/random/boot_id; pidof jetkvm_app jetkvm_app_debug")).trim();

test.afterEach(async ({ page }) => {
  if (!restore) return;
  const { settings, systemHostname } = restore;
  restore = undefined;
  await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
  await callJsonRpc(page, "setNetworkSettings", { settings }, 15_000).catch(() => undefined);
  await expect(async () => {
    await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 60_000 });
    expect(await callJsonRpc(page, "getNetworkSettings")).toEqual(settings);
    expect(await readSystemHostname()).toBe(systemHostname);
  }).toPass({ timeout: 150_000 });
});

test("a hostname change applies at once, without a reboot or a new connection", async ({
  page,
}) => {
  test.setTimeout(300_000);
  test.skip(!isIPv4(getDeviceHost()), "A hostname change can move a device reached by name");
  await skipWithoutDeviceShell();
  await ensureNoPasswordViaAPI();
  await ensureRpcReady(page, { navigateFirst: true });
  const original = (await callJsonRpc(page, "getNetworkSettings")) as NetworkSettings;
  restore = { settings: original, systemHostname: await readSystemHostname() };
  const before = await readBootAndApp();
  expect(before, "boot id and app pid").toMatch(/^[0-9a-f-]{36}\n\d+( \d+)*$/);
  const hostname = `jetkvm-e2e-${Date.now().toString(36)}`;

  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("link", { name: "Network", exact: true }).click();
  await expect(page.locator('[name="time_sync_mode"]')).toHaveAttribute("data-value", /.+/, {
    timeout: 20_000,
  });
  const peer = await page.evaluateHandle(() => window.__kvmTestHooks?._getPeerConnection?.());
  await page.locator('[name="hostname"]').fill(hostname);
  const save = page.getByRole("button", { name: "Save", exact: true }).first();
  await save.click();

  await expect(save).toBeDisabled({ timeout: 30_000 });
  await expect(page.getByText("This JetKVM is rebooting")).toBeHidden();
  await expect.poll(readSystemHostname, { timeout: 15_000 }).toBe(hostname);
  expect(await callJsonRpc(page, "getNetworkSettings")).toMatchObject({ hostname });
  expect(await readBootAndApp(), "no reboot and no app restart").toBe(before);
  expect(
    await page.evaluate(previous => {
      const current = window.__kvmTestHooks?._getPeerConnection?.();
      return current === previous && current?.connectionState === "connected";
    }, peer),
    "the page keeps its WebRTC connection",
  ).toBe(true);
  await peer.dispose();
});
