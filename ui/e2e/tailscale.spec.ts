import { exec } from "child_process";
import { createHash } from "crypto";
import * as fs from "fs";
import * as net from "net";
import * as os from "os";
import * as path from "path";
import * as tls from "tls";
import { promisify } from "util";

import { test, expect, type Browser, type Page } from "@playwright/test";

import type { LocalAccess, TailscaleStatus } from "../src/hooks/stores";
import {
  callJsonRpc,
  copyFileToDevice,
  ensureNoPasswordViaAPI,
  getDeviceHost,
  ensureRpcReady,
  openAccessSettings,
  rebootDeviceViaSSH,
  skipWithoutDeviceShell,
  sshExec,
  waitForWebRTCReady,
} from "./helpers";

const CONTROL_URL = process.env.TAILSCALE_CONTROL_URL ?? "";
const AUTH_KEY = process.env.TAILSCALE_AUTHKEY ?? "";
const LOGIN_ORIGIN = CONTROL_URL ? new URL(CONTROL_URL).origin : "https://login.tailscale.com";

const SCRIPT_RELEASES = [
  {
    version: "1.86.2",
    sha256: "61c6485308fd45c1a7e6be24adaf00406a5aba5ebd7c34fe73632c0992f137af",
    initScript: "/etc/init.d/S22tailscale",
  },
  {
    version: "1.106.4",
    sha256: "6ecc5b5f00c904fb2d43c4cde328093e7fce112f3b4a844012d455dc4671550a",
    initScript: "/userdata/init.d/S22tailscale",
  },
];

const SCRIPT_PATHS = [
  "/userdata/tailscale",
  "/userdata/tailscale.removed",
  "/userdata/init.d/S22tailscale",
  "/etc/init.d/S22tailscale",
  "/bin/tailscale",
];

const INSTALL_SCRIPT = path.join(
  path.dirname(new URL(import.meta.url).pathname),
  "fixtures",
  "install-tailscale.sh",
);

const execAsync = promisify(exec);

let scriptInstalledByTest = false;
let builtinUsedByTest = false;

test.describe.configure({ mode: "serial" });

async function openTailscaleSettings(page: Page) {
  await ensureRpcReady(page, { navigateFirst: true });
  await page.getByRole("button", { name: "Settings", exact: true }).click();
  await page.getByRole("link", { name: "Remote access", exact: true }).click();
  await page.getByRole("link", { name: "Tailscale", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Tailscale", exact: true, level: 1 })).toBeVisible(
    {
      timeout: 20_000,
    },
  );
}

function tailscaleBadge(page: Page, text: string) {
  return page.getByTestId("tailscale-status").getByText(text, { exact: true });
}

async function tailscaleStatus(page: Page) {
  return (await callJsonRpc(page, "getTailscaleStatus")) as TailscaleStatus;
}

async function skipWithoutBuiltinTailscale(page: Page) {
  await ensureNoPasswordViaAPI();
  await ensureRpcReady(page, { navigateFirst: true });
  const status = await tailscaleStatus(page);
  test.skip(!status.builtin, "the device runs a script-installed Tailscale");
  builtinUsedByTest = true;
}

async function deviceIceCandidateAddresses(page: Page) {
  return page.evaluate(async () => {
    const stats = await window.__kvmTestHooks!._getPeerConnection!()!.getStats();
    const addresses: string[] = [];
    stats.forEach(report => {
      if (report.type === "remote-candidate" && report.address) addresses.push(report.address);
    });
    return addresses;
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

async function fetchScriptRelease(version: string, sha256: string) {
  const dir = path.join(os.homedir(), ".cache", "jetkvm-tests");
  const archive = path.join(dir, `tailscale_${version}_arm.tgz`);
  const digest = (file: string) =>
    fs.existsSync(file) ? createHash("sha256").update(fs.readFileSync(file)).digest("hex") : "";
  if (digest(archive) !== sha256) {
    const response = await fetch(`https://pkgs.tailscale.com/stable/tailscale_${version}_arm.tgz`, {
      signal: AbortSignal.timeout(300_000),
    });
    expect(response.ok, `download Tailscale ${version}`).toBe(true);
    fs.mkdirSync(dir, { recursive: true });
    const partial = `${archive}.${process.pid}.tmp`;
    fs.writeFileSync(partial, Buffer.from(await response.arrayBuffer()));
    expect(digest(partial), `checksum of Tailscale ${version}`).toBe(sha256);
    fs.renameSync(partial, archive);
  }
  const extracted = fs.mkdtempSync(path.join(os.tmpdir(), "tailscale-"));
  await execAsync(`tar -xzf '${archive}' -C '${extracted}' --strip-components=1`);
  return extracted;
}

async function installScriptTailscale(version: string, sha256: string) {
  const extracted = await fetchScriptRelease(version, sha256);
  scriptInstalledByTest = true;
  try {
    await sshExec("mkdir -p /userdata/tailscale");
    for (const binary of ["tailscale", "tailscaled"]) {
      await copyFileToDevice(path.join(extracted, binary), `/userdata/tailscale/${binary}`);
    }
  } finally {
    fs.rmSync(extracted, { recursive: true, force: true });
  }
  await sshExec("chmod 755 /userdata/tailscale/tailscale /userdata/tailscale/tailscaled");
  await sshExec("cd /userdata/tailscale && ./tailscale configure jetkvm");
}

async function removeScriptTailscale() {
  await sshExec("killall tailscaled", true);
  await sshExec(`rm -rf ${SCRIPT_PATHS.join(" ")}`);
}

async function existingScriptPaths() {
  const out = await sshExec(
    `for p in ${SCRIPT_PATHS.join(" ")}; do if [ -e "$p" ] || [ -L "$p" ]; then echo "$p"; fi; done; echo checked`,
  );
  const lines = out.split("\n").filter(Boolean);
  expect(lines.pop()).toBe("checked");
  return lines;
}

async function scriptTailscaledRunning() {
  const out = (await sshExec('echo "pids:$(pidof tailscaled)"')).trim();
  expect(out).toMatch(/^pids:/);
  return out !== "pids:";
}

async function confirmSwitchToBuiltin(page: Page) {
  await page.getByRole("button", { name: "Switch", exact: true }).click();
  await page
    .locator("form")
    .filter({ has: page.getByRole("heading", { name: "Switch to the built-in client?" }) })
    .getByRole("button", { name: "Switch", exact: true })
    .click();
}

async function switchToBuiltinInUI(page: Page, tailnetIPv4: string) {
  await openTailscaleSettings(page);
  expect((await tailscaleStatus(page)).builtin).toBe(false);
  await confirmSwitchToBuiltin(page);

  await expect(page.getByText("Switched to the built-in Tailscale client")).toBeVisible({
    timeout: 60_000,
  });
  await expect
    .poll(
      async () => {
        const status = await tailscaleStatus(page);
        return status.builtin ? (status.self?.tailscaleIPs ?? []) : [];
      },
      { timeout: 60_000 },
    )
    .toContain(tailnetIPv4);
  await expect(tailscaleBadge(page, "Connected")).toBeVisible({ timeout: 30_000 });
  expect(await existingScriptPaths()).toEqual([]);
  expect(await scriptTailscaledRunning()).toBe(false);
}

const OTHER_CONTROL_URL = CONTROL_URL ? "" : "https://controlplane.example.com";
const LAST_REMOTE_WAY = "turn on local network access first: this is the last remote way in";

function answerOnNewConnection(
  port: number,
  secure: boolean,
  host = getDeviceHost(),
): Promise<string> {
  return new Promise(resolve => {
    const socket = secure
      ? tls.connect({ host, port, rejectUnauthorized: false })
      : net.connect({ host, port });
    let received = "";
    let secured = false;
    const done = (result: string) => {
      socket.destroy();
      resolve(result);
    };
    const closed = () =>
      done(received ? received.split("\r\n")[0] : secured ? "closed after TLS" : "closed");
    socket.setTimeout(10_000, () => done("timeout"));
    socket.on(secure ? "secureConnect" : "connect", () => {
      secured = secure;
      socket.write(`GET /device/status HTTP/1.1\r\nHost: ${host}\r\nConnection: close\r\n\r\n`);
    });
    socket.on("data", chunk => {
      received += chunk.toString();
      if (received.includes("\r\n")) done(received.split("\r\n")[0]);
    });
    socket.on("error", closed);
    socket.on("close", closed);
  });
}

function openSignalingSocket(): Promise<WebSocket> {
  return new Promise((resolve, reject) => {
    const socket = new WebSocket(`ws://${getDeviceHost()}/webrtc/signaling/client`);
    socket.onopen = () => resolve(socket);
    socket.onerror = () => reject(new Error("the signaling socket did not open"));
  });
}

function signalingSocket(): Promise<"open" | "closed" | "timeout"> {
  return new Promise(resolve => {
    const socket = new WebSocket(`ws://${getDeviceHost()}/webrtc/signaling/client`);
    const timer = setTimeout(() => resolve("timeout"), 10_000);
    socket.onopen = () => {
      clearTimeout(timer);
      socket.close();
      resolve("open");
    };
    socket.onerror = () => {
      clearTimeout(timer);
      resolve("closed");
    };
  });
}

async function joinTailnet(page: Page) {
  await callJsonRpc(page, "setTailscaleControlURL", { controlURL: CONTROL_URL }, 30_000);
  await callJsonRpc(page, "setTailscaleEnabled", { enabled: true }, 30_000);
  if (!(await tailscaleStatus(page)).running) {
    await callJsonRpc(page, "loginTailscale", { authKey: AUTH_KEY }, 60_000);
  }
  await expect
    .poll(async () => (await tailscaleStatus(page)).self?.tailscaleIPs ?? [], {
      timeout: 60_000,
    })
    .toContainEqual(expect.stringMatching(/^100\./));
  return (await tailscaleStatus(page)).self!.tailscaleIPs.find(ip => !ip.includes(":"))!;
}

test.afterAll(async ({ browser }) => {
  test.setTimeout(120_000);
  if (scriptInstalledByTest) await removeScriptTailscale();
  if (!builtinUsedByTest) return;
  await withPage(browser, process.env.JETKVM_URL!, async page => {
    await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
    const status = await tailscaleStatus(page);
    if (!status.builtin) return;
    if (status.running) await callJsonRpc(page, "logoutTailscale", {}, 30_000);
    await callJsonRpc(page, "setTailscaleEnabled", { enabled: false }, 30_000);
    await callJsonRpc(page, "setTailscaleControlURL", { controlURL: "" }, 30_000);
  });
});

test("enabling Tailscale brings up the tunnel interface and offers a login link", async ({
  page,
}) => {
  test.setTimeout(180_000);
  await skipWithoutBuiltinTailscale(page);
  await skipWithoutDeviceShell();

  await callJsonRpc(page, "setTailscaleEnabled", { enabled: false }, 30_000);
  await sshExec("rm -rf /userdata/jetkvm/tailscale");
  await callJsonRpc(page, "setTailscaleControlURL", { controlURL: CONTROL_URL }, 30_000);

  await openTailscaleSettings(page);
  const toggle = page.getByRole("switch", { name: "Enable Tailscale" });
  await expect(toggle).not.toBeChecked();
  expect((await sshExec("ip link show tailscale0", true)).trim()).toBe("");

  await toggle.click();
  await expect(toggle).toBeChecked({ timeout: 30_000 });

  await expect(tailscaleBadge(page, "Needs login")).toBeVisible({
    timeout: 60_000,
  });
  const loginLink = page.locator(`a[href^="${LOGIN_ORIGIN}/"]`);
  await expect(loginLink).toBeVisible({ timeout: 60_000 });
  expect(await sshExec("ip link show tailscale0")).toContain("tailscale0");

  await toggle.click();

  await expect(toggle).not.toBeChecked({ timeout: 30_000 });
  await expect(loginLink).toBeHidden();
  await expect
    .poll(async () => (await sshExec("ip link show tailscale0", true)).trim(), {
      timeout: 20_000,
    })
    .toBe("");
});

test("an auth key joins the tailnet, and the UI and WebRTC work over the tailnet address", async ({
  page,
  browser,
}) => {
  test.setTimeout(360_000);
  test.skip(!AUTH_KEY, "set TAILSCALE_AUTHKEY (and TAILSCALE_CONTROL_URL for a custom server)");
  await skipWithoutBuiltinTailscale(page);
  await skipWithoutDeviceShell();

  await callJsonRpc(page, "setTailscaleControlURL", { controlURL: CONTROL_URL }, 30_000);
  await openTailscaleSettings(page);
  await page.getByRole("switch", { name: "Enable Tailscale" }).click();
  await expect(tailscaleBadge(page, "Needs login")).toBeVisible({
    timeout: 60_000,
  });

  await page.getByRole("button", { name: "Use an auth key" }).click();
  await page.getByLabel("Auth key").fill(AUTH_KEY);
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(tailscaleBadge(page, "Connected")).toBeVisible({
    timeout: 60_000,
  });

  const joined = await tailscaleStatus(page);
  const tailnetIPv4 = joined.self!.tailscaleIPs.find(ip => !ip.includes(":"))!;
  expect(tailnetIPv4).toMatch(/^100\./);
  await expect(page.getByText(tailnetIPv4, { exact: true })).toBeVisible();
  expect(await sshExec("ip -4 addr show dev tailscale0")).toContain(`inet ${tailnetIPv4}/32`);

  await rebootDeviceViaSSH();
  await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
  await expect
    .poll(async () => (await tailscaleStatus(page)).self?.tailscaleIPs ?? [], {
      timeout: 60_000,
    })
    .toContain(tailnetIPv4);
  await expect
    .poll(async () => (await tailscaleStatus(page)).running, { timeout: 60_000 })
    .toBe(true);
  await page.close();

  await withPage(browser, `http://${tailnetIPv4}`, async tailnetPage => {
    await ensureRpcReady(tailnetPage, {
      navigateFirst: true,
      timeoutMs: 90_000,
    });
    await waitForWebRTCReady(tailnetPage);
    expect(await deviceIceCandidateAddresses(tailnetPage)).toContain(tailnetIPv4);
  });

  await withPage(browser, process.env.JETKVM_URL!, async lanPage => {
    await openTailscaleSettings(lanPage);
    await lanPage.getByRole("button", { name: "Log out", exact: true }).click();
    await expect(tailscaleBadge(lanPage, "Needs login")).toBeVisible({
      timeout: 60_000,
    });
    expect((await tailscaleStatus(lanPage)).self?.tailscaleIPs ?? []).toEqual([]);
  });
});

test("the exit node switch offers the default routes and forwards only tunnel traffic", async ({
  page,
}) => {
  test.setTimeout(360_000);
  test.skip(!AUTH_KEY, "set TAILSCALE_AUTHKEY (and TAILSCALE_CONTROL_URL for a custom server)");
  await skipWithoutBuiltinTailscale(page);
  await skipWithoutDeviceShell();
  const forwarding = async () =>
    (
      await sshExec("cat /proc/sys/net/ipv4/ip_forward /proc/sys/net/ipv6/conf/all/forwarding")
    ).trim();
  const exitNodeState = async () => (await tailscaleStatus(page)).exitNode;

  await joinTailnet(page);
  await openTailscaleSettings(page);
  const exitNode = page.getByRole("switch", { name: "Exit node" });
  await expect(exitNode).not.toBeChecked();
  expect(await forwarding()).toBe("0\n0");

  await exitNode.click();
  await expect(exitNode).toBeChecked({ timeout: 30_000 });
  await expect(
    page
      .getByText("Exit node needs approval", { exact: true })
      .or(page.getByTestId("tailscale-exit-node-status")),
  ).toBeVisible({ timeout: 30_000 });
  expect(await forwarding()).toBe("1\n1");
  const rules = await sshExec("nft list table inet jetkvm-exit-node");
  expect(rules).toContain("hook forward priority filter; policy drop;");
  expect(rules).toContain('iifname "tailscale0" oifname != "tailscale0" masquerade');

  await rebootDeviceViaSSH();
  await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
  await expect.poll(async () => (await exitNodeState())?.enabled, { timeout: 60_000 }).toBe(true);
  expect(await forwarding()).toBe("1\n1");

  await openTailscaleSettings(page);
  await expect(exitNode).toBeChecked({ timeout: 30_000 });
  await exitNode.click();
  await expect(exitNode).not.toBeChecked({ timeout: 30_000 });
  expect((await exitNodeState())?.enabled).toBe(false);
  expect(await forwarding()).toBe("0\n0");
  expect(await sshExec("nft list tables")).not.toContain("jetkvm-exit-node");
});

test("local network access turns off only through a remote way and then refuses the local network", async ({
  page,
  browser,
}) => {
  test.setTimeout(300_000);
  test.skip(!AUTH_KEY, "set TAILSCALE_AUTHKEY (and TAILSCALE_CONTROL_URL for a custom server)");
  await skipWithoutBuiltinTailscale(page);

  const tailnetIPv4 = await joinTailnet(page);
  const controlURL = (await tailscaleStatus(page)).controlURL;
  expect(
    ((await callJsonRpc(page, "getWireguardSettings")) as { enabled: boolean }).enabled,
    "WireGuard must be off so that Tailscale is the only remote way in",
  ).toBe(false);
  expect(
    ((await callJsonRpc(page, "getCloudState")) as { connected: boolean }).connected,
    "JetKVM Cloud must be off so that Tailscale is the only remote way in",
  ).toBe(false);
  const tlsWasOff = ["", "disabled"].includes(
    ((await callJsonRpc(page, "getTLSState")) as { mode: string }).mode,
  );
  try {
    if (tlsWasOff) {
      await callJsonRpc(page, "setTLSState", {
        state: { mode: "self-signed", certificate: "", privateKey: "" },
      });
    }
    await expect.poll(() => answerOnNewConnection(443, true), { timeout: 20_000 }).toMatch(/ 200 /);
    expect(await answerOnNewConnection(80, false)).toMatch(/ 200 /);

    expect(await callJsonRpc(page, "getLocalAccess")).toEqual({
      enabled: true,
      remoteSession: false,
    } satisfies LocalAccess);
    await expect(callJsonRpc(page, "setLocalAccess", { enabled: false })).rejects.toThrow(
      "open the web interface through Tailscale, NetBird, WireGuard or JetKVM Cloud to turn this off",
    );
    await openAccessSettings(page);
    await expect(page.getByRole("switch", { name: "Local network access" })).toBeDisabled({
      timeout: 30_000,
    });
    await expect(
      page.getByText("Open this page through Tailscale, NetBird or WireGuard to turn it off."),
    ).toBeVisible();

    const lanPage = page;
    const openLanSocket = await openSignalingSocket();
    await withPage(browser, `http://${tailnetIPv4}`, async tailnetPage => {
      try {
        await openAccessSettings(tailnetPage);
        const localAccess = tailnetPage.getByRole("switch", {
          name: "Local network access",
        });
        await expect(localAccess).toBeChecked({ timeout: 30_000 });
        await expect(localAccess).toBeEnabled();
        expect(openLanSocket.readyState).toBe(WebSocket.OPEN);
        await localAccess.click();
        const dialog = tailnetPage.getByRole("dialog");
        await expect(dialog).toContainText("Menu > Advanced > Local Access");
        await dialog.getByRole("button", { name: "Turn off" }).click();
        await expect(localAccess).not.toBeChecked({ timeout: 20_000 });

        for (const port of [80, 443]) {
          for (let attempt = 0; attempt < 3; attempt++) {
            expect(await answerOnNewConnection(port, port === 443), `port ${port}`).toBe("closed");
          }
        }
        expect(await answerOnNewConnection(443, true, tailnetIPv4)).toMatch(/ 200 /);
        await expect
          .poll(() => openLanSocket.readyState, { timeout: 10_000 })
          .toBe(WebSocket.CLOSED);
        expect(await signalingSocket()).toBe("closed");
        await expect(
          lanPage.evaluate(() =>
            fetch("/device/status", { cache: "no-store" }).then(r => r.status),
          ),
        ).rejects.toThrow();

        await expect(
          callJsonRpc(tailnetPage, "setLocalLoopbackOnly", { enabled: true }),
        ).rejects.toThrow("turn on local network access first");
        for (const [method, params] of [
          ["setTailscaleEnabled", { enabled: false }],
          ["logoutTailscale", {}],
          ["loginTailscale", { authKey: AUTH_KEY }],
          ["setTailscaleControlURL", { controlURL: OTHER_CONTROL_URL }],
        ] as const) {
          await expect(callJsonRpc(tailnetPage, method, params), method).rejects.toThrow(
            LAST_REMOTE_WAY,
          );
        }
        const status = await tailscaleStatus(tailnetPage);
        expect(status.running).toBe(true);
        expect(status.controlURL).toBe(controlURL);
        expect(await callJsonRpc(tailnetPage, "getLocalAccess")).toEqual({
          enabled: false,
          remoteSession: true,
        } satisfies LocalAccess);
        await tailnetPage.goto("/");
        await waitForWebRTCReady(tailnetPage);
        await openAccessSettings(tailnetPage);
        await expect(
          tailnetPage.getByRole("switch", { name: "Local network access" }),
        ).not.toBeChecked({ timeout: 30_000 });
      } finally {
        await callJsonRpc(tailnetPage, "setLocalAccess", { enabled: true }, 30_000);
      }
    });

    expect(await answerOnNewConnection(80, false)).toMatch(/ 200 /);
    expect(await answerOnNewConnection(443, true)).toMatch(/ 200 /);
    expect(await signalingSocket()).toBe("open");
  } finally {
    if (tlsWasOff) {
      await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 60_000 });
      await callJsonRpc(page, "setTLSState", {
        state: { mode: "disabled", certificate: "", privateKey: "" },
      });
    }
  }
});

test("switching a script installation keeps the tailnet address and removes the script files", async ({
  page,
}) => {
  test.setTimeout(900_000);
  test.skip(!AUTH_KEY, "set TAILSCALE_AUTHKEY to a reusable key (and TAILSCALE_CONTROL_URL)");
  await skipWithoutBuiltinTailscale(page);
  await skipWithoutDeviceShell();
  const loginServer = CONTROL_URL ? `--login-server=${CONTROL_URL} ` : "";

  for (const [index, release] of SCRIPT_RELEASES.entries()) {
    await test.step(`Tailscale ${release.version}`, async () => {
      await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
      await callJsonRpc(page, "setTailscaleEnabled", { enabled: false }, 30_000);
      await sshExec("rm -rf /userdata/jetkvm/tailscale");
      await installScriptTailscale(release.version, release.sha256);
      expect(await sshExec(`cat ${release.initScript}`)).toContain(
        "/userdata/tailscale/tailscaled",
      );
      await sshExec(`${release.initScript} start`);
      await expect
        .poll(async () => sshExec("tailscale status --json", true), { timeout: 30_000 })
        .toContain("BackendState");
      await sshExec(
        `tailscale up ${loginServer}--authkey=${AUTH_KEY} --hostname=jetkvm-e2e-script --timeout=12s`,
      );
      const scriptIPv4 = (await sshExec("tailscale ip -4")).trim();
      expect(scriptIPv4).toMatch(/^100\./);

      await switchToBuiltinInUI(page, scriptIPv4);

      if (index === SCRIPT_RELEASES.length - 1) {
        await rebootDeviceViaSSH();
        await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
        await expect
          .poll(async () => (await tailscaleStatus(page)).self?.tailscaleIPs ?? [], {
            timeout: 60_000,
          })
          .toContain(scriptIPv4);
        expect(await scriptTailscaledRunning()).toBe(false);
      }
    });
  }
});

test("a script installation that never logged in switches and the built-in client asks for a login", async ({
  page,
}) => {
  test.setTimeout(300_000);
  await skipWithoutBuiltinTailscale(page);
  await skipWithoutDeviceShell();
  const release = SCRIPT_RELEASES[SCRIPT_RELEASES.length - 1];

  await callJsonRpc(page, "setTailscaleEnabled", { enabled: false }, 30_000);
  await callJsonRpc(page, "setTailscaleControlURL", { controlURL: "" }, 30_000);
  await sshExec("rm -rf /userdata/jetkvm/tailscale");
  await installScriptTailscale(release.version, release.sha256);
  await sshExec(`${release.initScript} start`);
  await expect
    .poll(async () => sshExec("tailscale status --json", true), { timeout: 30_000 })
    .toContain('"BackendState": "NeedsLogin"');

  await openTailscaleSettings(page);
  await expect(tailscaleBadge(page, "Needs login")).toBeVisible({ timeout: 30_000 });
  await expect(
    page.getByText("This installation is not logged in. Switch to the built-in client to log in."),
  ).toBeVisible();
  await confirmSwitchToBuiltin(page);

  await expect(page.getByText("Switched to the built-in Tailscale client")).toBeVisible({
    timeout: 60_000,
  });
  await expect
    .poll(async () => (await tailscaleStatus(page)).builtin, { timeout: 60_000 })
    .toBe(true);
  await expect(tailscaleBadge(page, "Needs login")).toBeVisible({ timeout: 30_000 });
  await expect(page.getByRole("button", { name: "Use an auth key" })).toBeVisible();
  await expect(
    page
      .getByRole("button", { name: "Log in to Tailscale" })
      .or(page.getByRole("link", { name: "Log in to Tailscale" })),
  ).toBeVisible();
  expect(await existingScriptPaths()).toEqual([]);
  expect(await scriptTailscaledRunning()).toBe(false);
});

test("a user who installed with the install script switches and still reaches JetKVM over the tailnet", async ({
  page,
  browser,
}) => {
  test.setTimeout(600_000);
  test.skip(!AUTH_KEY, "set TAILSCALE_AUTHKEY to a reusable key (and TAILSCALE_CONTROL_URL)");
  await skipWithoutBuiltinTailscale(page);
  await skipWithoutDeviceShell();
  const release = SCRIPT_RELEASES[SCRIPT_RELEASES.length - 1];
  const upArgs = [
    CONTROL_URL ? `--login-server=${CONTROL_URL}` : "",
    `--authkey=${AUTH_KEY}`,
    "--hostname=jetkvm-e2e-script",
  ].join(" ");

  await callJsonRpc(page, "setTailscaleEnabled", { enabled: false }, 30_000);
  await sshExec("rm -rf /userdata/jetkvm/tailscale");
  await removeScriptTailscale();
  scriptInstalledByTest = true;
  await execAsync(
    `sh '${INSTALL_SCRIPT}' -y -v ${release.version} ${getDeviceHost()} -- ${upArgs}`,
    { timeout: 420_000 },
  );

  await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
  const scriptIPv4 = (await sshExec("tailscale ip -4")).trim();
  expect(scriptIPv4).toMatch(/^100\./);
  await switchToBuiltinInUI(page, scriptIPv4);
  await page.close();

  await withPage(browser, `http://${scriptIPv4}`, async tailnetPage => {
    await ensureRpcReady(tailnetPage, { navigateFirst: true, timeoutMs: 90_000 });
    await waitForWebRTCReady(tailnetPage);
    expect(await deviceIceCandidateAddresses(tailnetPage)).toContain(scriptIPv4);
  });
});

test("a switch cut off before the state copy leaves the device usable", async ({ page }) => {
  test.setTimeout(300_000);
  test.skip(!AUTH_KEY, "set TAILSCALE_AUTHKEY (and TAILSCALE_CONTROL_URL for a custom server)");
  await skipWithoutBuiltinTailscale(page);
  await skipWithoutDeviceShell();

  await callJsonRpc(page, "setTailscaleControlURL", { controlURL: CONTROL_URL }, 30_000);
  await callJsonRpc(page, "setTailscaleEnabled", { enabled: true }, 30_000);
  if (!(await tailscaleStatus(page)).running) {
    await callJsonRpc(page, "loginTailscale", { authKey: AUTH_KEY }, 60_000);
  }
  await expect
    .poll(async () => (await tailscaleStatus(page)).running, { timeout: 60_000 })
    .toBe(true);
  await sshExec("killall jetkvm_app jetkvm_app_debug", true);
  scriptInstalledByTest = true;
  await sshExec(
    "mkdir -p /userdata/tailscale.removed/var /userdata/init.d && " +
      "mv /userdata/jetkvm/tailscale/tailscaled.state /userdata/tailscale.removed/var/ && " +
      "printf '#!/bin/sh\\n/userdata/tailscale/tailscaled > /dev/null 2>&1 &\\n' > /userdata/init.d/S22tailscale && " +
      "chmod 755 /userdata/init.d/S22tailscale && sync",
  );
  await rebootDeviceViaSSH();

  await ensureRpcReady(page, { navigateFirst: true, timeoutMs: 90_000 });
  await openTailscaleSettings(page);
  await expect(tailscaleBadge(page, "Needs login")).toBeVisible({ timeout: 60_000 });
  const status = await tailscaleStatus(page);
  expect(status.builtin).toBe(true);
  expect(status.enabled).toBe(true);
  expect(await existingScriptPaths()).toContain("/userdata/tailscale.removed");
  await removeScriptTailscale();
});
