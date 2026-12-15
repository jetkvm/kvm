import { test, expect } from "@playwright/test";

import type { TailscaleStatus } from "../src/hooks/stores";
import {
  callJsonRpc,
  ensureNoPasswordViaAPI,
  ensureRpcReady,
  getDeviceHost,
  selectOption,
  waitForWebRTCReady,
  withRpcPage,
} from "./helpers";

test.use({ ignoreHTTPSErrors: true });

let restore = false;

test.afterEach(async ({ browser }) => {
  if (!restore) return;
  restore = false;
  await withRpcPage(browser, async page => {
    await callJsonRpc(page, "setTLSState", { state: { mode: "disabled" } }, 15_000);
    expect(await callJsonRpc(page, "getTLSState")).toMatchObject({ mode: "disabled" });
  });
});

test("HTTPS turned on in the welcome step opens the KVM on https, and Settings turns it off", async ({
  page,
  browser,
}) => {
  test.setTimeout(180_000);
  const host = getDeviceHost();
  const httpsStatus = `https://${host}/device/status`;
  const httpsAnswers = () =>
    page.request.get(httpsStatus, { timeout: 3000 }).then(
      () => true,
      () => false,
    );
  await ensureNoPasswordViaAPI();
  await ensureRpcReady(page, { navigateFirst: true });
  expect(await callJsonRpc(page, "getTLSState")).toMatchObject({ mode: "disabled" });
  const tailscale = (await callJsonRpc(page, "getTailscaleStatus")) as TailscaleStatus;
  test.skip(
    Boolean(tailscale.enabled && tailscale.certDomains?.length),
    "With a Tailscale certificate the welcome step offers trusted HTTPS instead of self-signed",
  );

  await page.goto("/welcome/https");
  const turnOn = page.getByRole("button", { name: "Turn on HTTPS", exact: true });
  await expect(turnOn).toBeEnabled({ timeout: 30_000 });
  restore = true;
  await turnOn.click();

  await page.waitForURL(`https://${host}/`, { timeout: 30_000 });
  await waitForWebRTCReady(page, 60_000);
  expect(await callJsonRpc(page, "getTLSState")).toMatchObject({ mode: "self-signed" });
  expect(await httpsAnswers(), "the HTTPS listener answers").toBe(true);

  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("link", { name: "Password and HTTPS", exact: true }).click();
  const mode = page.getByTestId("tls-mode-select");
  await expect(mode).toHaveAttribute("data-value", "self-signed", { timeout: 20_000 });
  await selectOption(mode, "disabled");
  await expect(page.getByText("HTTPS settings saved")).toBeVisible({ timeout: 15_000 });

  await expect
    .poll(httpsAnswers, { message: "the HTTPS listener stops", timeout: 20_000 })
    .toBe(false);
  await withRpcPage(browser, async httpPage => {
    expect(await callJsonRpc(httpPage, "getTLSState")).toMatchObject({ mode: "disabled" });
  });
  restore = false;
});

test("HTTPS stops every time it is turned off", async ({ page }) => {
  test.setTimeout(120_000);
  const httpsStatus = `https://${getDeviceHost()}/device/status`;
  const httpsAnswers = () =>
    page.request.get(httpsStatus, { timeout: 3000 }).then(
      () => true,
      () => false,
    );
  await ensureNoPasswordViaAPI();
  await ensureRpcReady(page, { navigateFirst: true });
  expect(await callJsonRpc(page, "getTLSState")).toMatchObject({ mode: "disabled" });

  restore = true;
  for (let round = 1; round <= 4; round++) {
    await callJsonRpc(page, "setTLSState", { state: { mode: "self-signed" } }, 15_000);
    expect(await httpsAnswers(), `round ${round}: HTTPS answers as soon as it is on`).toBe(true);
    await callJsonRpc(page, "setTLSState", { state: { mode: "disabled" } }, 15_000);
    await expect
      .poll(httpsAnswers, { message: `round ${round}: the HTTPS listener stops`, timeout: 10_000 })
      .toBe(false);
  }
  restore = false;
});
