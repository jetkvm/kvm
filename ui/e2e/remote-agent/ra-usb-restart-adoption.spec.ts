import { execSync } from "child_process";

import { test, expect, type Page } from "@playwright/test";

import {
  HID_KEY,
  SSH_OPTS,
  callJsonRpc,
  ensureNoPasswordViaAPI,
  ensureRpcReady,
  getLedState,
  restartAppViaSSH,
  sendAbsMouseMove,
  sendKeypress,
  tapKey,
  waitForLedState,
  waitForWebRTCReady,
  skipWithoutDeviceShell,
} from "../helpers";
import {
  KEY,
  createRemoteAgent,
  waitForKeyboardReady,
  skipWithoutRemoteHost,
} from "./remote-agent";

// With the camera off, an app restart keeps the previous instance's gadget
// bound when nothing in the configuration changed, so the host never sees a
// disconnect. With the camera on, the kernel disconnects the gadget when the
// app closes the camera's video node, so these tests turn the camera off.
// They pin the two things the new process has to do on its own in that case:
// release inputs the old process left pressed, and carry over the host's LED
// state, which the host only sends again after an enumeration.

const agent = createRemoteAgent();

test.beforeEach(async () => {
  await skipWithoutDeviceShell();
});

test.describe.configure({ mode: "serial" });

let page: Page;
let savedDevices: Record<string, boolean> | undefined;

function remoteHostExec(cmd: string, timeoutMs = 15_000): string {
  const target = process.env.JETKVM_REMOTE_HOST;
  if (!target) throw new Error("JETKVM_REMOTE_HOST not set");
  const escaped = cmd.replace(/'/g, "'\\''");
  return execSync(`ssh ${SSH_OPTS} ${target} '${escaped}'`, {
    encoding: "utf8",
    timeout: timeoutMs,
  });
}

// The host assigns a new device number on every enumeration. An unchanged
// number across the restart proves the gadget was adopted, so whatever the
// host observed afterwards came from the new process, not from a re-plug.
function findGadgetDeviceNumber(): number | null {
  const out = remoteHostExec(
    "for d in /sys/bus/usb/devices/*-*/; do " +
      '[ -f "$d/manufacturer" ] || continue; ' +
      'grep -qi jetkvm "$d/manufacturer" 2>/dev/null || continue; ' +
      'cat "$d/devnum"; break; ' +
      "done",
  ).trim();
  const devnum = parseInt(out, 10);
  return devnum > 0 ? devnum : null;
}

function gadgetDeviceNumber(): number {
  const devnum = findGadgetDeviceNumber();
  expect(devnum, "gadget not found on the remote host").not.toBeNull();
  return devnum!;
}

async function waitForReenumeration(previous: number | null, timeout: number): Promise<number> {
  await expect
    .poll(
      () => {
        const devnum = findGadgetDeviceNumber();
        return devnum !== null && devnum !== previous;
      },
      {
        message: "host should enumerate the gadget again",
        timeout,
        intervals: [1000],
      },
    )
    .toBe(true);
  return gadgetDeviceNumber();
}

async function reconnect(): Promise<void> {
  await page.goto("/", { waitUntil: "networkidle" });
  await waitForWebRTCReady(page);
  await ensureRpcReady(page);
}

async function setUsbDevices(devices: Record<string, boolean>): Promise<void> {
  const before = findGadgetDeviceNumber();
  await callJsonRpc(page, "setUsbDevices", { devices }, 30_000);
  await waitForReenumeration(before, 30_000);
  await agent!.waitForInputDevices(["keyboard", "absolute_mouse", "relative_mouse"], 30_000);
}

test.beforeAll(async ({ browser }) => {
  test.setTimeout(120_000);
  skipWithoutRemoteHost();
  await Promise.all([agent!.ensureDeployed(), ensureNoPasswordViaAPI()]);

  page = await browser.newPage();
  await reconnect();
  await agent!.waitForInputDevices(["keyboard", "absolute_mouse", "relative_mouse"], 30_000);

  const devices = (await callJsonRpc(page, "getUsbDevices")) as Record<string, boolean>;
  if (devices.camera) {
    savedDevices = devices;
    await setUsbDevices({ ...devices, camera: false });
  }
});

test.afterAll(async () => {
  test.setTimeout(120_000);
  try {
    if (savedDevices) {
      await reconnect();
      await setUsbDevices(savedDevices);
    }
  } finally {
    if (page) await page.close();
  }
});

test("app restart releases keys the previous process left held @ssh", async () => {
  test.setTimeout(90_000);

  expect(
    (await waitForKeyboardReady(agent!, page, 30_000)).length,
    "keyboard must work before the test",
  ).toBeGreaterThan(0);

  await agent!.clearKeyboardEvents();
  await sendKeypress(page, HID_KEY.LEFT_SHIFT, true);
  await sendKeypress(page, HID_KEY.SPACE, true);

  await expect
    .poll(
      async () => {
        const events = await agent!.getKeyboardEvents();
        return (
          events.some(ev => ev.code === KEY.LEFT_SHIFT && ev.type === "key_press") &&
          events.some(ev => ev.code === KEY.SPACE && ev.type === "key_press")
        );
      },
      { message: "host should see both keys pressed", timeout: 5_000 },
    )
    .toBe(true);

  const before = gadgetDeviceNumber();

  // SIGTERM: the old process exits without releasing anything.
  await restartAppViaSSH();

  await expect
    .poll(
      async () => {
        const events = await agent!.getKeyboardEvents();
        return (
          events.some(ev => ev.code === KEY.LEFT_SHIFT && ev.type === "key_release") &&
          events.some(ev => ev.code === KEY.SPACE && ev.type === "key_release")
        );
      },
      {
        message: "new process should release both keys on the host",
        timeout: 15_000,
      },
    )
    .toBe(true);

  expect(gadgetDeviceNumber(), "gadget must not re-enumerate on app restart").toBe(before);

  await reconnect();
});

test("app restart keeps the host's keyboard LED state @ssh", async () => {
  test.setTimeout(90_000);

  expect(
    (await waitForKeyboardReady(agent!, page, 30_000)).length,
    "keyboard must work before the test",
  ).toBeGreaterThan(0);

  const initial = await getLedState(page);
  expect(initial, "LED state should be available").not.toBeNull();
  const toggled = !initial!.caps_lock;

  await tapKey(page, HID_KEY.CAPS_LOCK);
  await waitForLedState(page, "caps_lock", toggled);

  const before = gadgetDeviceNumber();

  try {
    await restartAppViaSSH();
    await reconnect();

    expect(gadgetDeviceNumber(), "gadget must not re-enumerate on app restart").toBe(before);

    // Nothing toggled Caps Lock since the restart and the host sent no new
    // LED report, so this is the state the new process carried over.
    await waitForLedState(page, "caps_lock", toggled, 10_000);
  } finally {
    await tapKey(page, HID_KEY.CAPS_LOCK);
    await waitForLedState(page, "caps_lock", initial!.caps_lock).catch(() => {});
  }
});

test("app restart releases an absolute mouse button once @ssh", async () => {
  test.setTimeout(120_000);

  const press = { x: 16384, y: 16384 };
  const away = { x: 8192, y: 8192 };

  await agent!.clearMouseEvents();
  await sendAbsMouseMove(page, press.x, press.y, 1);
  await expect
    .poll(
      async () =>
        (await agent!.getMouseEvents()).some(ev => ev.type === "mouse_button" && ev.value === 1),
      { message: "host should see the button pressed", timeout: 5_000 },
    )
    .toBe(true);

  const before = gadgetDeviceNumber();
  await restartAppViaSSH();

  await expect
    .poll(
      async () =>
        (await agent!.getMouseEvents()).some(ev => ev.type === "mouse_button" && ev.value === 0),
      {
        message: "new process should release the button on the host",
        timeout: 15_000,
      },
    )
    .toBe(true);
  expect(gadgetDeviceNumber(), "gadget must not re-enumerate on app restart").toBe(before);

  // Park the cursor elsewhere. A release replayed at the press position on
  // the next restart would show up on the host as a move back to it.
  await reconnect();
  await agent!.expectMouseMove(() => sendAbsMouseMove(page, away.x, away.y));
  await agent!.clearMouseEvents();

  await restartAppViaSSH();
  await new Promise(r => setTimeout(r, 3_000));
  expect(await agent!.getMouseEvents(), "second restart must not replay the release").toEqual([]);
  expect(gadgetDeviceNumber(), "gadget must not re-enumerate on app restart").toBe(before);

  await reconnect();
});

test("a gadget the previous process left soft-disconnected is rebound @ssh", async () => {
  test.setTimeout(90_000);

  const before = gadgetDeviceNumber();

  // The app soft-disconnects before it rebinds. A process that dies in
  // between leaves the UDC bound and the gadget attached, which is all the
  // adoption check used to look at, while the host sees nothing.
  await restartAppViaSSH({
    beforeStart: "echo disconnect > /sys/class/udc/$(ls /sys/class/udc | head -n1)/soft_connect",
  });

  await waitForReenumeration(before, 20_000);
  await reconnect();
  await agent!.waitForInputDevices(["keyboard", "absolute_mouse", "relative_mouse"], 30_000);
  expect(
    (await waitForKeyboardReady(agent!, page, 30_000)).length,
    "keyboard must work after the rebind",
  ).toBeGreaterThan(0);
});

test("a forced rebind drops the inherited absolute mouse press @ssh", async () => {
  test.setTimeout(120_000);

  const press = { x: 24576, y: 24576 };

  await agent!.clearMouseEvents();
  await sendAbsMouseMove(page, press.x, press.y, 1);
  await expect
    .poll(
      async () =>
        (await agent!.getMouseEvents()).some(ev => ev.type === "mouse_button" && ev.value === 1),
      { message: "host should see the button pressed", timeout: 5_000 },
    )
    .toBe(true);

  // A config write always rebinds: the host re-enumerates and releases the
  // button itself, so the recorded press is stale from here on.
  const before = gadgetDeviceNumber();
  const devices = await callJsonRpc(page, "getUsbDevices");
  await callJsonRpc(page, "setUsbDevices", { devices });
  const after = await waitForReenumeration(before, 30_000);
  await agent!.waitForInputDevices(["keyboard", "absolute_mouse", "relative_mouse"], 30_000);

  // The restart adopts the gadget. The fresh host device sits at (0, 0), so
  // a replayed release at the press position would show up as a move.
  await agent!.clearMouseEvents();
  await restartAppViaSSH();
  await new Promise(r => setTimeout(r, 3_000));
  expect(
    await agent!.getMouseEvents(),
    "restart must not replay a release from before the rebind",
  ).toEqual([]);
  expect(gadgetDeviceNumber(), "gadget must not re-enumerate on app restart").toBe(after);

  await reconnect();
});

test("clearing a custom USB serial reaches the host and survives app restart @ssh", async () => {
  test.setTimeout(90_000);
  const original = (await callJsonRpc(page, "getUsbConfig")) as {
    vendor_id: string;
    product_id: string;
    serial_number: string;
    manufacturer: string;
    product: string;
  };
  const serial = "e2e-restart-serial";
  const hostSerial = () =>
    remoteHostExec(
      "for d in /sys/bus/usb/devices/*-*/; do " +
        '[ -f "$d/manufacturer" ] || continue; ' +
        'grep -qi jetkvm "$d/manufacturer" 2>/dev/null || continue; ' +
        'cat "$d/serial" 2>/dev/null || true; break; done',
    ).trim();
  try {
    await callJsonRpc(page, "setUsbConfig", {
      usbConfig: { ...original, serial_number: serial },
    });
    await expect.poll(hostSerial, { timeout: 15_000 }).toBe(serial);
    const customDevice = gadgetDeviceNumber();
    await restartAppViaSSH();
    expect(gadgetDeviceNumber(), "custom serial must be adopted without re-enumerating").toBe(
      customDevice,
    );
    expect(hostSerial()).toBe(serial);
    await reconnect();

    await callJsonRpc(page, "setUsbConfig", {
      usbConfig: { ...original, serial_number: "" },
    });
    await expect
      .poll(
        async () => {
          const present = findGadgetDeviceNumber();
          return present !== null && present !== customDevice && hostSerial() === "";
        },
        { message: "host must enumerate with the custom serial removed", timeout: 15_000 },
      )
      .toBe(true);
    const emptySerialDevice = gadgetDeviceNumber();
    for (let restart = 0; restart < 2; restart++) {
      await restartAppViaSSH();
      expect(gadgetDeviceNumber(), "cleared serial must not trigger a startup rebind").toBe(
        emptySerialDevice,
      );
      expect(hostSerial()).toBe("");
      await reconnect();
      expect((await waitForKeyboardReady(agent!, page, 15_000)).length).toBeGreaterThan(0);
    }
  } finally {
    await reconnect();
    await callJsonRpc(page, "setUsbConfig", { usbConfig: original });
  }
});
