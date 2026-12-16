import * as fs from "fs";
import { isIPv4 } from "net";
import * as os from "os";
import * as path from "path";

import { test, expect, type Page } from "@playwright/test";

import {
  getCurrentVersion,
  getDeviceHost,
  rebootDeviceViaSSH,
  reconnectAfterReboot,
  callJsonRpc,
  ensureNoPasswordViaAPI,
  ensureRpcReady,
  loginLocal,
  verifyHidAndVideo,
  waitForDeviceDown,
  createMockUpdateServer,
  deployBinaryToDevice,
  getOTAEnvVars,
  fetchLatestStableRelease,
  downloadFile,
  resetConfigViaSSH,
  restartAppViaSSH,
  sshExec,
  type MockUpdateServer,
  type StableReleaseInfo,
  type OTAEnvVars,
} from "./helpers";

const PASSWORD = "TestPassword123";

const MACROS = [
  {
    id: "upgrade-macro",
    name: "Upgrade macro",
    steps: [{ keys: ["KeyA"], modifiers: ["ControlLeft"], delay: 50 }],
    sortOrder: 1,
  },
];
const WAKE_ON_LAN_DEVICES = [{ name: "Upgrade host", macAddress: "02:00:00:00:00:01" }];
const BACKLIGHT = { max_brightness: 32, dim_after: 60, off_after: 600 };
const HOSTNAME = "jetkvm-e2e-upgrade";

async function changeSettings(page: Page): Promise<Record<string, unknown>> {
  const presets = (await callJsonRpc(page, "getEDIDPresets")) as { name: string; edid: string }[];
  const edid = presets
    .slice(1)
    .find(p => p.name.includes("1920x1080"))!
    .edid.toLowerCase();
  const usbDevices = {
    ...((await callJsonRpc(page, "getUsbDevices")) as Record<string, boolean>),
    mass_storage: false,
  };

  await callJsonRpc(page, "setAutoUpdateState", { enabled: false });
  await callJsonRpc(page, "setKeyboardLayout", { layout: "de-DE" });
  await callJsonRpc(page, "setKeyboardMacros", { params: { macros: MACROS } });
  await callJsonRpc(page, "setWakeOnLanDevices", { params: { devices: WAKE_ON_LAN_DEVICES } });
  await callJsonRpc(page, "setDisplayRotation", { params: { rotation: "90" } });
  await callJsonRpc(page, "setBacklightSettings", { params: BACKLIGHT });
  await callJsonRpc(page, "setStreamQualityFactor", { factor: 0.5 });
  await callJsonRpc(page, "setUsbDevices", { devices: usbDevices }, 30_000);
  await callJsonRpc(page, "setEDID", { edid }, 30_000);

  return {
    getAutoUpdateState: false,
    getKeyboardLayout: "de-DE",
    getKeyboardMacros: MACROS,
    getWakeOnLanDevices: WAKE_ON_LAN_DEVICES,
    getDisplayRotation: { rotation: "90" },
    getBacklightSettings: BACKLIGHT,
    getStreamQualityFactor: 0.5,
    getUsbDevices: usbDevices,
    getEDID: edid,
    getNetworkSettings: { hostname: HOSTNAME },
  };
}

async function readSettings(page: Page, getters: string[]): Promise<Record<string, unknown>> {
  const settings: Record<string, unknown> = {};
  for (const getter of getters) settings[getter] = await callJsonRpc(page, getter);
  return settings;
}

/**
 * Validates that a device set up on the latest stable production release can
 * OTA-upgrade to the locally-built binary and keep its password, its settings
 * and working video and HID.
 *
 * Uses custom_app_version to bypass GPG signature checks (the locally-built
 * binary is unsigned). This mirrors the customVersionUpdate code path.
 */
test.describe("OTA Upgrade from Latest Stable", () => {
  test.skip(!isIPv4(getDeviceHost()), "A hostname change can move a device reached by name");
  test.setTimeout(420000);

  let mockServer: MockUpdateServer;
  let stableRelease: StableReleaseInfo;
  let downloadedBinaryPath: string;
  let env: OTAEnvVars;

  test.beforeAll(async () => {
    test.setTimeout(420000);
    env = getOTAEnvVars();
    stableRelease = await fetchLatestStableRelease();

    downloadedBinaryPath = path.join(os.tmpdir(), `jetkvm_stable_${stableRelease.appVersion}`);
    await downloadFile(stableRelease.appUrl, downloadedBinaryPath);

    mockServer = await createMockUpdateServer({
      binaryPath: env.releasePath,
      version: env.releaseVersion,
    });

    await deployBinaryToDevice(downloadedBinaryPath);
    await resetConfigViaSSH();
    const config = JSON.stringify({ update_api_url: mockServer.url });
    await sshExec(`echo '${config}' > /userdata/kvm_config.json && sync`);
    await rebootDeviceViaSSH();
  });

  test("upgrade from latest stable keeps the setup @ota", async ({ page }) => {
    let settings: Record<string, unknown> = {};

    await test.step("Set up the stable release", async () => {
      const setup = await page.request.post("/device/setup", {
        headers: { Origin: new URL(process.env.JETKVM_URL!).origin },
        data: { localAuthMode: "password", password: PASSWORD },
      });
      expect(setup.ok(), "POST /device/setup").toBe(true);
      await ensureRpcReady(page, { navigateFirst: true });
      expect(await getCurrentVersion(page), "Baseline should be production version").toBe(
        stableRelease.appVersion,
      );

      settings = await changeSettings(page);

      const network = (await callJsonRpc(page, "getNetworkSettings")) as Record<string, unknown>;
      await Promise.all([
        waitForDeviceDown(page, "device must reboot after the setup", 60_000),
        callJsonRpc(page, "setNetworkSettings", { settings: { ...network, hostname: HOSTNAME } })
          .catch(() => undefined)
          .then(() => sshExec("reboot", true)),
      ]);
      await reconnectAfterReboot(page, 0);
    });

    await test.step("Verify settings, HID and video before the update", async () => {
      expect(await readSettings(page, Object.keys(settings))).toMatchObject(settings);
      await verifyHidAndVideo(page);
    });

    await test.step("Trigger update", async () => {
      await page.goto(`/settings/general/update?custom_app_version=${env.releaseVersion}`);
      await page.waitForLoadState("networkidle");

      const updateButton = page.locator('[data-testid="update-now-button"]');
      await expect(updateButton).toBeVisible({ timeout: 20000 });
      await updateButton.click();

      await expect(page.getByText(/downloading|verifying|installing|awaiting reboot/i)).toBeVisible(
        { timeout: 30000 },
      );
    });

    await test.step("Reconnect after reboot with the session from before the update", async () => {
      await reconnectAfterReboot(page, 35000);
      expect(await getCurrentVersion(page)).toBe(env.releaseVersion);
    });

    await test.step("Log in with the password from before the update", async () => {
      await page.context().clearCookies();
      await page.goto("/");
      await loginLocal(page, PASSWORD);
      await ensureRpcReady(page);
    });

    await test.step("Verify settings, HID and video after the update", async () => {
      expect(await readSettings(page, Object.keys(settings))).toMatchObject(settings);
      await verifyHidAndVideo(page);
    });
  });

  test.afterAll(async () => {
    test.setTimeout(420000);
    await mockServer?.close();
    if (downloadedBinaryPath && fs.existsSync(downloadedBinaryPath)) {
      fs.unlinkSync(downloadedBinaryPath);
    }

    await resetConfigViaSSH();
    await restartAppViaSSH();
    await ensureNoPasswordViaAPI();
  });
});
