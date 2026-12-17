import { execSync } from "child_process";

import { test, expect, type Page } from "@playwright/test";

import {
  HID_KEY,
  SSH_OPTS,
  callJsonRpc,
  ensureNoPasswordViaAPI,
  ensureRpcReady,
  skipWithoutDeviceShell,
  sshExec,
  tapKey,
} from "../helpers";
import {
  captureHardwareState,
  configureTestUSB,
  restoreHardwareState,
  type HardwareState,
} from "../helpers/hardware-state";
import { createRemoteAgent, waitForKeyboardReady, skipWithoutRemoteHost } from "./remote-agent";

const agent = createRemoteAgent();

const TEST_IMAGE = "e2e-hid-timeout-test.img";

test.describe.configure({ mode: "serial" });

let page: Page;
let originalHardware: HardwareState | undefined;

function remoteHostExec(cmd: string, timeoutMs = 15_000): string {
  const target = process.env.JETKVM_REMOTE_HOST;
  if (!target) throw new Error("JETKVM_REMOTE_HOST not set");
  const escaped = cmd.replace(/'/g, "'\\''");
  return execSync(`ssh ${SSH_OPTS} ${target} '${escaped}'`, {
    encoding: "utf8",
    timeout: timeoutMs,
  });
}

function remoteHostRootWrite(value: string, file: string) {
  remoteHostExec(
    `if [ "$(id -u)" = 0 ]; then echo -n "${value}" > ${file}; else echo -n "${value}" | sudo -n tee ${file} > /dev/null; fi`,
    10_000,
  );
}

function findGadgetHidInterfaces(): { name: string; protocol: string }[] {
  const out = remoteHostExec(
    "for d in /sys/bus/usb/devices/*-*/; do " +
      '[ -f "$d/manufacturer" ] || continue; ' +
      'grep -qi jetkvm "$d/manufacturer" 2>/dev/null || continue; ' +
      'for i in "$d"*:*/; do ' +
      '[ -f "$i/bInterfaceClass" ] || continue; ' +
      '[ "$(cat "$i/bInterfaceClass")" = "03" ] || continue; ' +
      'echo "$(basename "$i") $(cat "$i/bInterfaceProtocol")"; ' +
      "done; " +
      "done",
  );
  return out
    .trim()
    .split("\n")
    .filter(Boolean)
    .map(line => {
      const [name, protocol] = line.split(" ");
      return { name, protocol };
    });
}

function findGadgetKeyboardInterface(): string {
  return findGadgetHidInterfaces().find(i => i.protocol === "01")?.name ?? "";
}

function gadgetDevnum(iface: string): string {
  const device = iface.split(":")[0];
  return remoteHostExec(`cat /sys/bus/usb/devices/${device}/devnum 2>/dev/null || true`).trim();
}

function gadgetBlockDevice(): string | undefined {
  const result = JSON.parse(remoteHostExec("lsblk -SJ -o NAME,VENDOR,TRAN")) as {
    blockdevices: {
      name: string;
      vendor: string | null;
      tran: string | null;
    }[];
  };
  return result.blockdevices.find(
    device => device.tran === "usb" && device.vendor?.trim() === "JetKVM",
  )?.name;
}

function rebindUsbhid(iface: string) {
  remoteHostExec(
    `if [ "$(id -u)" = 0 ]; then echo -n "${iface}" > /sys/bus/usb/drivers/usbhid/bind 2>/dev/null || true; else echo -n "${iface}" | sudo -n tee /sys/bus/usb/drivers/usbhid/bind > /dev/null 2>&1 || true; fi`,
    10_000,
  );
}

test.beforeAll(async ({ browser }) => {
  skipWithoutRemoteHost();

  await Promise.all([agent!.ensureDeployed(), ensureNoPasswordViaAPI()]);

  page = await browser.newPage();
  await page.goto("/", { waitUntil: "networkidle" });
  await ensureRpcReady(page);
  originalHardware = await captureHardwareState(page);
  await configureTestUSB(page, originalHardware);
  await agent!.waitForInputDevices(["keyboard", "absolute_mouse", "relative_mouse"], 30_000);
});

test.afterAll(async () => {
  try {
    if (page && originalHardware) await restoreHardwareState(page, originalHardware);
  } finally {
    if (page) await page.close();
  }
});

test("keyboard self-recovers when HID writes time out while USB stays configured (#1512)", async () => {
  test.setTimeout(240_000);

  const before = await waitForKeyboardReady(agent!, page, 30_000);
  expect(before.length, "keyboard round-trip must work before the test").toBeGreaterThan(0);
  const devices = (await callJsonRpc(page, "getUsbDevices")) as {
    mass_storage: boolean;
  };

  const iface = findGadgetKeyboardInterface();
  expect(iface, "JetKVM keyboard interface not found on remote host").toMatch(/^[\d.-]+:\d+\.\d+$/);

  try {
    remoteHostRootWrite(iface, "/sys/bus/usb/drivers/usbhid/unbind");

    for (let i = 0; i < 8; i++) {
      await tapKey(page, HID_KEY.SPACE);
      await new Promise(r => setTimeout(r, 250));
    }

    const events = await waitForKeyboardReady(agent!, page, 120_000);
    expect(
      events.length,
      "keyboard did not self-recover after HID write timeouts (issue #1512)",
    ).toBeGreaterThan(0);

    if (devices.mass_storage) {
      // Seeing the USB interface alone is insufficient: after a soft
      // reconnect HID can work while the first SCSI INQUIRY hangs forever.
      // The host creates a block device only once storage enumeration works.
      await expect
        .poll(
          () => {
            const result = JSON.parse(remoteHostExec("lsblk -SJ -o NAME,VENDOR,TRAN")) as {
              blockdevices: { vendor: string | null; tran: string | null }[];
            };
            return result.blockdevices.some(
              device => device.tran === "usb" && device.vendor?.trim() === "JetKVM",
            );
          },
          {
            timeout: 15_000,
            message: "mass storage must enumerate after HID recovery",
          },
        )
        .toBe(true);
    }
  } finally {
    rebindUsbhid(iface);
  }
});

test("a mounted image stays when the host reads no HID report @ssh", async () => {
  test.setTimeout(240_000);
  await skipWithoutDeviceShell();

  const devices = (await callJsonRpc(page, "getUsbDevices")) as {
    mass_storage: boolean;
  };
  test.skip(!devices.mass_storage, "needs mass storage to mount an image");

  const before = await waitForKeyboardReady(agent!, page, 30_000);
  expect(before.length, "keyboard round-trip must work before the test").toBeGreaterThan(0);

  await sshExec(
    `mkdir -p /userdata/jetkvm/images && dd if=/dev/zero of=/userdata/jetkvm/images/${TEST_IMAGE} bs=1M count=8 2>/dev/null`,
  );
  try {
    await callJsonRpc(page, "unmountImage").catch(() => undefined);
    await callJsonRpc(page, "mountWithStorage", {
      filename: TEST_IMAGE,
      mode: "Disk",
    });

    const interfaces = findGadgetHidInterfaces().map(i => i.name);
    expect(interfaces.length, "JetKVM HID interfaces not found on remote host").toBeGreaterThan(1);
    const devnum = gadgetDevnum(interfaces[0]);
    await expect
      .poll(gadgetBlockDevice, {
        timeout: 15_000,
        message: "the mounted image must appear",
      })
      .toBeTruthy();
    const blockDevice = gadgetBlockDevice();

    try {
      for (const iface of interfaces) {
        remoteHostRootWrite(iface, "/sys/bus/usb/drivers/usbhid/unbind");
      }

      const end = Date.now() + 75_000;
      while (Date.now() < end) {
        await tapKey(page, HID_KEY.SPACE);
        await new Promise(r => setTimeout(r, 2_000));
        expect(gadgetDevnum(interfaces[0]), "the KVM re-enumerated USB").toBe(devnum);
        expect(gadgetBlockDevice(), "the mounted image disappeared").toBe(blockDevice);
      }
    } finally {
      for (const iface of interfaces) rebindUsbhid(iface);
    }

    const after = await waitForKeyboardReady(agent!, page, 30_000);
    expect(after.length, "keyboard must work once the host reads HID again").toBeGreaterThan(0);
    expect(gadgetDevnum(interfaces[0]), "the KVM re-enumerated USB").toBe(devnum);
  } finally {
    await callJsonRpc(page, "unmountImage").catch(() => undefined);
    await sshExec(`rm -f /userdata/jetkvm/images/${TEST_IMAGE}`, true);
  }
});
