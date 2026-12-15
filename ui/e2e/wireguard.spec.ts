import { spawn, execFile, type ChildProcess } from "child_process";
import { generateKeyPairSync, randomBytes } from "crypto";
import { createSocket } from "dgram";
import * as fs from "fs";
import * as os from "os";
import * as path from "path";
import { createInterface } from "readline";
import { promisify } from "util";

import { test, expect, type Browser, type Page } from "@playwright/test";

import {
  callJsonRpc,
  ensureNoPasswordViaAPI,
  ensureRpcReady,
  getLocalNetworkIP,
  restartAppViaSSH,
  skipWithoutDeviceShell,
  sshExec,
} from "./helpers";

interface WireguardSettings {
  enabled: boolean;
  private_key?: string;
  addresses: string[];
  listen_port?: number;
  mtu?: number;
  peers: { public_key: string; endpoint?: string; allowed_ips: string[] }[];
}

interface WireguardStatus {
  enabled: boolean;
  up: boolean;
  publicKey?: string;
  error?: string;
  peers: { rxBytes: number; txBytes: number }[];
}

const execFileAsync = promisify(execFile);

const REPO_ROOT = path.resolve(path.dirname(new URL(import.meta.url).pathname), "../..");
const DEVICE_ADDRESS = "10.99.0.5";
const PEER_ADDRESS = "10.99.0.1";
const VPN_RANGE = "10.99.0.0/24";
const MTU = 1380;

let workDir = "";
let peerBinary = "";
let peerProcess: ChildProcess | null = null;
let forward = "";
let peerPort = 0;
let peerPublicKey = "";
let peerPrivateKey = "";
let presharedKey = "";

test.describe.configure({ mode: "serial" });

function rawKey(der: Buffer) {
  return der.subarray(der.length - 32).toString("base64");
}

function freeUdpPort() {
  return new Promise<number>((resolve, reject) => {
    const socket = createSocket("udp4");
    socket.once("error", reject);
    socket.bind(0, () => {
      const { port } = socket.address();
      socket.close(() => resolve(port));
    });
  });
}

async function startPeer(devicePublicKey: string) {
  const child = spawn(peerBinary, [], { stdio: ["pipe", "pipe", "inherit"] });
  peerProcess = child;
  child.stdin.write(
    JSON.stringify({
      privateKey: peerPrivateKey,
      devicePublicKey,
      presharedKey,
      listenPort: peerPort,
      address: PEER_ADDRESS,
      deviceAddress: DEVICE_ADDRESS,
      deviceTargetPort: 80,
      mtu: MTU,
    }) + "\n",
  );
  const lines = createInterface({ input: child.stdout });
  const ready = await new Promise<{ forward: string }>((resolve, reject) => {
    lines.once("line", line => resolve(JSON.parse(line)));
    child.once("exit", code => reject(new Error(`the WireGuard peer exited with code ${code}`)));
  });
  forward = ready.forward;
}

async function throughTunnel(pathname: string) {
  const response = await fetch(`http://${forward}${pathname}`, {
    signal: AbortSignal.timeout(5_000),
  });
  return { status: response.status, body: await response.text() };
}

async function tunnelAnswers() {
  try {
    const { status, body } = await throughTunnel("/device/status");
    return status === 200 && JSON.parse(body).isSetup === true;
  } catch {
    return false;
  }
}

async function openWireguardSettings(page: Page) {
  await ensureRpcReady(page, { navigateFirst: true });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("link", { name: "WireGuard", exact: true }).click();
  await expect(page.getByText("Enable WireGuard", { exact: true })).toBeVisible({
    timeout: 20_000,
  });
}

function enableToggle(page: Page) {
  return page.getByRole("checkbox").first();
}

async function settings(page: Page) {
  return (await callJsonRpc(page, "getWireguardSettings")) as WireguardSettings;
}

async function status(page: Page) {
  return (await callJsonRpc(page, "getWireguardStatus")) as WireguardStatus;
}

async function savedOnDevice() {
  const config = JSON.parse(await sshExec("cat /userdata/kvm_config.json"));
  return config.wireguard_config as WireguardSettings;
}

async function saveEndpoint(page: Page, endpoint: string) {
  await page.locator("#wireguard-peer-0-endpoint").fill(endpoint);
  await page.getByTestId("wireguard-save").click();
  await expect(page.getByText("WireGuard settings saved. Reconnecting…")).toBeVisible({
    timeout: 20_000,
  });
}

async function withPage(browser: Browser, fn: (page: Page) => Promise<void>) {
  const context = await browser.newContext({ baseURL: process.env.JETKVM_URL });
  const page = await context.newPage();
  try {
    await fn(page);
  } finally {
    await context.close();
  }
}

test.beforeAll(async () => {
  test.setTimeout(300_000);
  workDir = fs.mkdtempSync(path.join(os.tmpdir(), "wireguard-e2e-"));
  peerBinary = path.join(workDir, "wireguard-peer");
  await execFileAsync("go", ["build", "-o", peerBinary, "./e2e/wireguard-peer"], {
    cwd: REPO_ROOT,
    timeout: 280_000,
  });

  const keys = generateKeyPairSync("x25519");
  peerPrivateKey = rawKey(keys.privateKey.export({ type: "pkcs8", format: "der" }));
  peerPublicKey = rawKey(keys.publicKey.export({ type: "spki", format: "der" }));
  presharedKey = randomBytes(32).toString("base64");
  peerPort = await freeUdpPort();
});

test.afterAll(async ({ browser }) => {
  test.setTimeout(120_000);
  peerProcess?.kill();
  if (workDir) fs.rmSync(workDir, { recursive: true, force: true });
  await withPage(browser, async page => {
    await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
    await callJsonRpc(
      page,
      "setWireguardSettings",
      { settings: { enabled: false, private_key: "********", addresses: [], peers: [] } },
      30_000,
    );
  });
});

test("saving without a key fails and WireGuard stays off", async ({ page }) => {
  test.setTimeout(120_000);
  await skipWithoutDeviceShell();
  await ensureNoPasswordViaAPI();
  await ensureRpcReady(page, { navigateFirst: true });
  await callJsonRpc(
    page,
    "setWireguardSettings",
    { settings: { enabled: false, private_key: "", addresses: [], peers: [] } },
    30_000,
  );

  await openWireguardSettings(page);
  await expect(enableToggle(page)).not.toBeChecked();
  await expect(page.getByTestId("wireguard-save")).toBeDisabled();

  await enableToggle(page).check();
  await page.getByTestId("wireguard-save").click();

  await expect(page.getByText(/a private key is required/)).toBeVisible({ timeout: 20_000 });
  expect((await settings(page)).enabled).toBe(false);
  expect((await savedOnDevice()).enabled).toBe(false);
  expect((await sshExec("ip link show wg0", true)).trim()).toBe("");
});

test("a tunnel set up on the page connects, and the web UI answers through it", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);
  await enableToggle(page).check();

  await page.getByTestId("wireguard-generate-key").click();
  await expect(page.locator("code").first()).toBeVisible({ timeout: 20_000 });
  const devicePublicKey = (await status(page)).publicKey ?? "";
  await expect(page.locator("code").first()).toHaveText(devicePublicKey);
  await startPeer(devicePublicKey);
  expect(await tunnelAnswers()).toBe(false);

  await page.locator("#wireguard-addresses").fill(`${DEVICE_ADDRESS}/24`);
  await page.locator("#wireguard-mtu").fill(String(MTU));
  await page.getByTestId("wireguard-add-peer").click();
  await page.locator("#wireguard-peer-0-name").fill("e2e peer");
  await page.locator("#wireguard-peer-0-public-key").fill(peerPublicKey);
  await page.locator("#wireguard-peer-0-endpoint").fill(`${getLocalNetworkIP()}:${peerPort}`);
  await page.locator("#wireguard-peer-0-allowed-ips").fill(VPN_RANGE);
  await page.locator("#wireguard-peer-0-preshared-key").fill(presharedKey);
  await page.getByTestId("wireguard-save").click();

  await expect(page.getByTestId("wireguard-status")).toHaveText("Connected", { timeout: 40_000 });
  await expect(page.getByTestId("wireguard-save")).toBeDisabled();
  await expect.poll(tunnelAnswers, { timeout: 20_000 }).toBe(true);
  const index = await throughTunnel("/");
  expect(index.status).toBe(200);
  expect(index.body).toContain("<title>JetKVM</title>");

  expect(await sshExec("ip link show wg0")).toContain(`mtu ${MTU} `);
  expect(await sshExec("ip addr show wg0")).toContain(`inet ${DEVICE_ADDRESS}/32 `);
  expect(await sshExec("ip rule")).toMatch(
    new RegExp(`31000:\\s+from ${DEVICE_ADDRESS.replaceAll(".", "\\.")} lookup 19019`),
  );
  expect(await sshExec("ip route show table main")).not.toContain("wg0");
  expect((await status(page)).peers[0].rxBytes).toBeGreaterThan(0);

  const stored = await savedOnDevice();
  expect(stored.enabled).toBe(true);
  expect(stored.mtu).toBe(MTU);
  expect((await settings(page)).private_key).toBe("********");
});

test("settings that cannot be applied are not saved, and the tunnel still works after a restart", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);

  const sockets = await sshExec("netstat -uln");
  const usedPort = sockets.match(/^udp\s+\d+\s+\d+\s+(?:0\.0\.0\.0|:::):(\d+)\s/m)?.[1];
  expect(usedPort, `a UDP port in use on the device:\n${sockets}`).toBeTruthy();

  await page.locator("#wireguard-listen-port").fill(usedPort!);
  await page.getByTestId("wireguard-save").click();
  await expect(page.getByText(/nothing was saved/)).toBeVisible({ timeout: 20_000 });

  expect((await settings(page)).listen_port ?? 0).toBe(0);
  expect((await savedOnDevice()).listen_port ?? 0).toBe(0);
  expect((await status(page)).error ?? "").toBe("");
  await expect.poll(tunnelAnswers, { timeout: 30_000 }).toBe(true);

  await page.getByTestId("wireguard-discard").click();
  await expect(page.locator("#wireguard-listen-port")).toHaveValue("");

  await restartAppViaSSH();
  await expect.poll(tunnelAnswers, { timeout: 60_000 }).toBe(true);
});

test("an endpoint name that does not resolve is named on the page", async ({ page }) => {
  test.setTimeout(120_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);

  await saveEndpoint(page, "no-such-host.invalid:51820");

  await expect(
    page.getByText("The address of no-such-host.invalid was not found.", { exact: false }),
  ).toBeVisible({ timeout: 30_000 });
  await expect(page.getByTestId("wireguard-status")).toHaveText("Connecting");
  expect(await tunnelAnswers()).toBe(false);
});

test("a peer that does not answer is reported, and the report goes away when it answers", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);
  const unanswered = page.getByText("This peer does not answer.", { exact: false });

  await saveEndpoint(page, `${getLocalNetworkIP()}:${await freeUdpPort()}`);
  await expect(unanswered).toBeHidden();
  await expect(unanswered).toBeVisible({ timeout: 40_000 });

  await saveEndpoint(page, `${getLocalNetworkIP()}:${peerPort}`);
  await expect(page.getByTestId("wireguard-status")).toHaveText("Connected", { timeout: 40_000 });
  await expect(unanswered).toBeHidden();
  await expect.poll(tunnelAnswers, { timeout: 20_000 }).toBe(true);
});

test("an imported config fills the form with its MTU and without its default route", async ({
  page,
}) => {
  test.setTimeout(120_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);
  const before = await settings(page);

  await page.getByTestId("wireguard-import").click();
  await page
    .locator("#wireguard-import")
    .fill(
      [
        "[Interface]",
        "Address = 10.44.0.2/24",
        "DNS = 10.44.0.1",
        "MTU = 1300",
        "",
        "[Peer]",
        `PublicKey = ${peerPublicKey}`,
        "Endpoint = vpn.example.com:51820",
        "AllowedIPs = 10.44.0.0/24, 0.0.0.0/0",
        "PersistentKeepalive = 30",
      ].join("\n"),
    );
  await page.getByTestId("wireguard-import-apply").click();

  await expect(page.locator("#wireguard-addresses")).toHaveValue("10.44.0.2/24");
  await expect(page.locator("#wireguard-mtu")).toHaveValue("1300");
  await expect(page.locator("#wireguard-peer-0-endpoint")).toHaveValue("vpn.example.com:51820");
  await expect(page.locator("#wireguard-peer-0-allowed-ips")).toHaveValue("10.44.0.0/24");
  await expect(page.locator("#wireguard-peer-0-keepalive")).toHaveValue("30");
  await expect(page.getByText(/The DNS setting \(10\.44\.0\.1\) was skipped/)).toBeVisible();
  await expect(page.getByText(/Allowed IP 0\.0\.0\.0\/0 was removed/)).toBeVisible();
  await expect(page.getByText(/The MTU setting was skipped/)).toBeHidden();

  await page.getByTestId("wireguard-discard").click();
  await expect(page.locator("#wireguard-addresses")).toHaveValue(`${DEVICE_ADDRESS}/24`);
  await expect(page.locator("#wireguard-mtu")).toHaveValue(String(MTU));
  expect(await settings(page)).toEqual(before);
});

test("turning WireGuard off removes the interface and its routing rule", async ({ page }) => {
  test.setTimeout(120_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);
  await expect.poll(tunnelAnswers, { timeout: 20_000 }).toBe(true);

  await enableToggle(page).uncheck();
  await page.getByTestId("wireguard-save").click();
  await expect(page.getByText("WireGuard settings saved. The tunnel is stopped.")).toBeVisible({
    timeout: 20_000,
  });

  expect((await sshExec("ip link show wg0", true)).trim()).toBe("");
  expect(await sshExec("ip rule")).not.toContain("19019");
  expect(await tunnelAnswers()).toBe(false);
  expect((await savedOnDevice()).enabled).toBe(false);
});
