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
  peers:
    | {
        public_key: string;
        endpoint?: string;
        allowed_ips: string[];
        persistent_keepalive: number;
      }[]
    | null;
}

interface WireguardStatus {
  enabled: boolean;
  up: boolean;
  publicKey?: string;
  listenPort?: number;
  error?: string;
  peers: { rxBytes: number; txBytes: number }[];
}

const execFileAsync = promisify(execFile);

const REPO_ROOT = path.resolve(path.dirname(new URL(import.meta.url).pathname), "../..");
const DEVICE_ADDRESS = "10.99.0.5";
const PEER_ADDRESS = "10.99.0.1";
const MTU = 1380;

let workDir = "";
let peerBinary = "";
let peerProcess: ChildProcess | null = null;
let forward = "";
let peerPort = 0;
let peerPublicKey = "";
let peerPrivateKey = "";
let devicePublicKey = "";
let devicePrivateKey = "";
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

async function startPeer() {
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
  await page.getByRole("link", { name: "Remote access", exact: true }).click();
  await page.getByRole("link", { name: "WireGuard", exact: true }).click();
  await expect(page.getByRole("heading", { name: "WireGuard", exact: true })).toBeVisible({
    timeout: 20_000,
  });
}

function enableToggle(page: Page) {
  return page.getByTestId("wireguard-enabled");
}

function peerStatus(page: Page) {
  return page.getByTestId("wireguard-peer-status");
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

async function editConfig(page: Page, change: (text: string) => string) {
  await page.getByTestId("wireguard-edit").click();
  const config = page.locator("#wireguard-config");
  await config.fill(change(await config.inputValue()));
  await page.getByTestId("wireguard-save").click();
}

async function saveEndpoint(page: Page, endpoint: string) {
  await editConfig(page, text => text.replace(/^Endpoint = .*$/m, `Endpoint = ${endpoint}`));
  await expect(page.getByTestId("wireguard-edit")).toBeVisible({ timeout: 20_000 });
}

function clientConfig(endpoint: string) {
  return [
    "[Interface]",
    `PrivateKey = ${devicePrivateKey}`,
    `Address = ${DEVICE_ADDRESS}/24`,
    `DNS = ${PEER_ADDRESS}`,
    `MTU = ${MTU}`,
    "",
    "[Peer]",
    `PublicKey = ${peerPublicKey}`,
    `PresharedKey = ${presharedKey}`,
    `Endpoint = ${endpoint}`,
    "AllowedIPs = 0.0.0.0/0, ::/0",
    "PersistentKeepalive = 0",
    "",
  ].join("\n");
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

function keyPair() {
  const keys = generateKeyPairSync("x25519");
  return {
    privateKey: rawKey(keys.privateKey.export({ type: "pkcs8", format: "der" })),
    publicKey: rawKey(keys.publicKey.export({ type: "spki", format: "der" })),
  };
}

test.beforeAll(async () => {
  test.setTimeout(300_000);
  workDir = fs.mkdtempSync(path.join(os.tmpdir(), "wireguard-e2e-"));
  peerBinary = path.join(workDir, "wireguard-peer");
  await execFileAsync("go", ["build", "-o", peerBinary, "./e2e/wireguard-peer"], {
    cwd: REPO_ROOT,
    timeout: 280_000,
  });

  ({ privateKey: peerPrivateKey, publicKey: peerPublicKey } = keyPair());
  ({ privateKey: devicePrivateKey, publicKey: devicePublicKey } = keyPair());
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

test("with no setup there is one card and no switch, and a config that cannot be used keeps its text with the error", async ({
  page,
}) => {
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
  await expect(page.getByTestId("wireguard-add-file")).toBeVisible();
  await expect(enableToggle(page)).toBeHidden();

  await page.getByTestId("wireguard-paste").click();
  const unusable = `[Interface]\nAddress = ${DEVICE_ADDRESS}/24\n\n[Peer]\nPublicKey = not-a-key\n`;
  await page.locator("#wireguard-config").fill(unusable);
  await page.getByTestId("wireguard-save").click();

  await expect(page.getByTestId("wireguard-error")).toHaveText(
    "Public key is not a valid WireGuard key",
    { timeout: 20_000 },
  );
  await expect(page.locator("#wireguard-config")).toHaveValue(unusable);

  const stored = await savedOnDevice();
  expect(stored.enabled).toBe(false);
  expect(stored.peers ?? []).toEqual([]);
  expect((await sshExec("ip link show wg0", true)).trim()).toBe("");
});

test("a client config file connects at once, and the web UI answers through the tunnel", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await skipWithoutDeviceShell();
  await startPeer();
  expect(await tunnelAnswers()).toBe(false);
  const mainRoutesBefore = await sshExec("ip route show table main");

  await openWireguardSettings(page);
  await page.getByTestId("wireguard-file").setInputFiles({
    name: "jetkvm.conf",
    mimeType: "text/plain",
    buffer: Buffer.from(clientConfig(`${getLocalNetworkIP()}:${peerPort}`)),
  });

  await expect(peerStatus(page)).toHaveText("Connected", { timeout: 40_000 });
  await expect(enableToggle(page)).toBeChecked();
  await expect(page.getByTestId("wireguard-peer")).toContainText(getLocalNetworkIP());
  await expect(page.getByText(devicePublicKey, { exact: true })).toBeVisible();
  await expect(page.getByText(peerPublicKey, { exact: true })).toBeVisible();
  await expect.poll(tunnelAnswers, { timeout: 20_000 }).toBe(true);
  const index = await throughTunnel("/");
  expect(index.status).toBe(200);
  expect(index.body).toContain("<title>JetKVM</title>");

  expect(await sshExec("ip link show wg0")).toContain(`mtu ${MTU} `);
  expect(await sshExec("ip addr show wg0")).toContain(`inet ${DEVICE_ADDRESS}/32 `);
  expect(await sshExec("ip rule")).toMatch(
    new RegExp(`31000:\\s+from ${DEVICE_ADDRESS.replaceAll(".", "\\.")} lookup 19019`),
  );
  expect(await sshExec("ip route show table main")).toBe(mainRoutesBefore);
  expect((await status(page)).peers[0].rxBytes).toBeGreaterThan(0);

  const stored = await savedOnDevice();
  expect(stored.enabled).toBe(true);
  expect(stored.mtu).toBe(MTU);
  expect(stored.peers?.[0].persistent_keepalive).toBe(25);
  expect((await settings(page)).private_key).toBe("********");
});

test("settings that cannot be applied are not saved, and the tunnel still works after a restart", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);

  const sockets = await sshExec("netstat -uln");
  const ownPort = String((await status(page)).listenPort);
  const usedPort = [...sockets.matchAll(/^udp\s+\d+\s+\d+\s+(?:0\.0\.0\.0|:::):(\d+)\s/gm)]
    .map(match => match[1])
    .find(port => port !== ownPort);
  expect(usedPort, `a UDP port in use on the device:\n${sockets}`).toBeTruthy();

  await editConfig(page, text =>
    text.replace("[Interface]", `[Interface]\nListenPort = ${usedPort}`),
  );
  await expect(page.getByTestId("wireguard-error")).toContainText("nothing was saved", {
    timeout: 20_000,
  });
  await expect(page.locator("#wireguard-config")).toHaveValue(
    new RegExp(`^ListenPort = ${usedPort}$`, "m"),
  );

  expect((await settings(page)).listen_port ?? 0).toBe(0);
  expect((await savedOnDevice()).listen_port ?? 0).toBe(0);
  expect((await status(page)).error ?? "").toBe("");
  await expect.poll(tunnelAnswers, { timeout: 30_000 }).toBe(true);

  await page.getByTestId("wireguard-cancel").click();
  await expect(peerStatus(page)).toHaveText("Connected", { timeout: 20_000 });

  await restartAppViaSSH();
  await expect.poll(tunnelAnswers, { timeout: 60_000 }).toBe(true);
});

test("an endpoint name that does not resolve is named on the peer", async ({ page }) => {
  test.setTimeout(120_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);

  await saveEndpoint(page, "no-such-host.invalid:51820");

  await expect(peerStatus(page)).toHaveText("Server not found", { timeout: 30_000 });
  await expect(page.getByTestId("wireguard-peer-detail")).toHaveText(
    "The name no-such-host.invalid does not resolve.",
  );
  expect(await tunnelAnswers()).toBe(false);
});

test("a peer that does not answer is reported, and the report goes away when it answers", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);

  await saveEndpoint(page, `${getLocalNetworkIP()}:${await freeUdpPort()}`);
  await expect(peerStatus(page)).toHaveText("Connecting");
  await expect(peerStatus(page)).toHaveText("No answer", { timeout: 40_000 });

  await saveEndpoint(page, `${getLocalNetworkIP()}:${peerPort}`);
  await expect(peerStatus(page)).toHaveText("Connected", { timeout: 40_000 });
  await expect.poll(tunnelAnswers, { timeout: 20_000 }).toBe(true);
});

test("turning WireGuard off removes the tunnel and keeps the setup in view, and on connects again", async ({
  page,
}) => {
  test.setTimeout(120_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);
  await expect.poll(tunnelAnswers, { timeout: 20_000 }).toBe(true);

  await enableToggle(page).click();
  await expect(enableToggle(page)).not.toBeChecked({ timeout: 20_000 });
  await expect(peerStatus(page)).toHaveText("Off");
  await expect(page.getByTestId("wireguard-edit")).toBeVisible();
  await expect(page.getByTestId("wireguard-remove")).toBeVisible();
  await expect(page.getByTestId("wireguard-add-file")).toBeHidden();

  expect((await sshExec("ip link show wg0", true)).trim()).toBe("");
  expect(await sshExec("ip rule")).not.toContain("19019");
  expect(await tunnelAnswers()).toBe(false);
  const stored = await savedOnDevice();
  expect(stored.enabled).toBe(false);
  expect(stored.peers?.map(peer => peer.public_key)).toEqual([peerPublicKey]);

  await page.getByRole("link", { name: "Remote access", exact: true }).last().click();
  const saved = page.getByRole("region", { name: "Your connections" });
  const wireguard = saved.getByRole("link", { name: "WireGuard" });
  await expect(wireguard).toContainText("Off");
  await wireguard.click();

  await enableToggle(page).click();
  await expect(peerStatus(page)).toHaveText("Connected", { timeout: 40_000 });
  await expect.poll(tunnelAnswers, { timeout: 20_000 }).toBe(true);
});

test("Remove shows when WireGuard is off, deletes the config and keeps the device's key", async ({
  page,
}) => {
  test.setTimeout(120_000);
  await skipWithoutDeviceShell();
  await openWireguardSettings(page);

  await expect(page.getByTestId("wireguard-remove")).toBeHidden();
  await enableToggle(page).click();
  await page.getByTestId("wireguard-remove").click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Remove", exact: true })
    .last()
    .click();

  await expect(page.getByTestId("wireguard-add-file")).toBeVisible({ timeout: 20_000 });
  await expect(enableToggle(page)).toBeHidden();
  await expect(page.getByTestId("wireguard-peer")).toBeHidden();
  expect((await sshExec("ip link show wg0", true)).trim()).toBe("");
  expect(await tunnelAnswers()).toBe(false);
  const stored = await savedOnDevice();
  expect(stored.enabled).toBe(false);
  expect(stored.peers ?? []).toEqual([]);
  expect(stored.addresses ?? []).toEqual([]);
  expect((await status(page)).publicKey).toBe(devicePublicKey);
});
