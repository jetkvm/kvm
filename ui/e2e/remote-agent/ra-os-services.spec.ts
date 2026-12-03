import { createHash, randomBytes } from "node:crypto";
import { test, expect, type Page } from "@playwright/test";

import {
  callJsonRpc,
  ensureRpcReady,
  restartAppViaSSH,
  skipWithoutCapability,
  skipWithoutDeviceShell,
} from "../helpers";
import { agent, registerSharedSession, remoteHostExec } from "./shared";
import { waitForKeyboardReady } from "./remote-agent";

interface OsServicesSettings {
  enabled: boolean;
}

interface HostDrive {
  name: string;
  lun: number;
  type: "rom" | "disk";
}

interface HostGadget {
  path: string;
  devnum: number;
  interfaces: string[];
  drives: HostDrive[];
}

const OS_SERVICES_INTERFACE = "ff/4a/01";
const INSTALL_LINK = "jetkvm.com/os-services/install";

let page: Page;
let original: OsServicesSettings | undefined;
test.afterAll(async () => {
  if (!page || !original) return;
  await page.goto("/", { waitUntil: "networkidle" });
  await ensureRpcReady(page);
  try {
    await callJsonRpc(page, "unmountImage");
  } finally {
    await callJsonRpc(
      page,
      "setOsServicesSettings",
      { settings: { enabled: original.enabled } },
      30_000,
    );
  }
});

registerSharedSession(p => {
  page = p;
});
test.describe.configure({ mode: "serial" });

function hostGadgets(): HostGadget[] {
  return JSON.parse(
    remoteHostExec(`python3 - <<'PY'
import json
from pathlib import Path
gadgets = []
for d in Path('/sys/bus/usb/devices').glob('*-*'):
    if ':' in d.name:
        continue
    try:
        if 'jetkvm' not in (d / 'manufacturer').read_text().lower():
            continue
        devnum = int((d / 'devnum').read_text())
    except (OSError, ValueError):
        continue
    interfaces = []
    for i in sorted(d.glob(d.name + ':*')):
        try:
            interfaces.append('/'.join((i / n).read_text().strip() for n in ('bInterfaceClass', 'bInterfaceSubClass', 'bInterfaceProtocol')))
        except OSError:
            pass
    drives = []
    for unit in sorted(d.glob(d.name + ':*/host*/target*/*:*:*:*')):
        kind = {'0': 'disk', '5': 'rom'}.get((unit / 'type').read_text().strip())
        for b in (unit / 'block').glob('*'):
            if kind:
                drives.append({'name': b.name, 'lun': int(unit.name.split(':')[-1]), 'type': kind})
    gadgets.append({'path': str(d), 'devnum': devnum, 'interfaces': interfaces, 'drives': drives})
print(json.dumps(gadgets))
PY`),
  ) as HostGadget[];
}

function hostGadget(): HostGadget | null {
  const gadgets = hostGadgets();
  return gadgets.length === 1 ? gadgets[0] : null;
}

async function setEnabled(enabled: boolean) {
  await callJsonRpc(page, "setOsServicesSettings", { settings: { enabled } }, 30_000);
}

async function waitForInterface(present: boolean): Promise<HostGadget> {
  await expect
    .poll(() => hostGadget()?.interfaces.includes(OS_SERVICES_INTERFACE) ?? null, {
      timeout: 30_000,
      intervals: [1000],
    })
    .toBe(present);
  return hostGadget()!;
}

test.beforeAll(async () => {
  await skipWithoutCapability(page, "os_services");
  expect(hostGadgets().length, "the host must have one JetKVM").toBe(1);
  original = (await callJsonRpc(page, "getOsServicesSettings")) as OsServicesSettings;
});

test("the host sees the OS Services interface only while the switch is on", async () => {
  test.setTimeout(120_000);

  await setEnabled(false);
  const off = await waitForInterface(false);

  await setEnabled(true);
  const on = await waitForInterface(true);
  expect(on.interfaces.length).toBe(off.interfaces.length + 1);
  expect((await waitForKeyboardReady(agent!, page, 30_000)).length).toBeGreaterThan(0);

  await setEnabled(false);
  const offAgain = await waitForInterface(false);
  expect(offAgain.interfaces).toEqual(off.interfaces);
  expect((await waitForKeyboardReady(agent!, page, 30_000)).length).toBeGreaterThan(0);
});

test("with OS Services on, an app restart enumerates the KVM again once and the keyboard works @ssh", async () => {
  test.setTimeout(150_000);
  await skipWithoutDeviceShell();

  await setEnabled(true);
  const before = (await waitForInterface(true)).devnum;

  await restartAppViaSSH();

  await expect
    .poll(
      () => {
        const devnum = hostGadget()?.devnum;
        return devnum !== undefined && devnum !== before;
      },
      { message: "the host must enumerate the KVM again", timeout: 30_000, intervals: [1000] },
    )
    .toBe(true);
  const after = (await waitForInterface(true)).devnum;

  await page.goto("/", { waitUntil: "networkidle" });
  await ensureRpcReady(page);
  expect((await waitForKeyboardReady(agent!, page, 30_000)).length).toBeGreaterThan(0);
  expect(hostGadget()?.devnum, "the KVM must enumerate one time only").toBe(after);
});

test("the host reads the OS Services installer disc", async () => {
  test.setTimeout(120_000);

  await callJsonRpc(page, "unmountImage");
  await callJsonRpc(page, "mountBuiltinInstaller", {}, 30_000);

  await expect
    .poll(
      () => {
        const drive = hostGadget()?.drives.find(d => d.type === "rom");
        if (!drive) return 0;
        return Number(
          remoteHostExec(
            `sudo -n dd if=/dev/${drive.name} bs=2048 count=300 2>/dev/null | grep -a -c '${INSTALL_LINK}' || true`,
          ).trim(),
        );
      },
      { timeout: 30_000, intervals: [2000] },
    )
    .toBeGreaterThan(0);

  await callJsonRpc(page, "unmountImage");
});

async function uploadImage(filename: string, data: Buffer) {
  const start = (await callJsonRpc(page, "startStorageFileUpload", {
    filename,
    size: data.length,
  })) as { dataChannel: string };
  const response = await page.request.post(
    `/storage/upload?uploadId=${encodeURIComponent(start.dataChannel)}`,
    { data },
  );
  expect(response.status()).toBe(200);
}

function hostDriveHash(type: HostDrive["type"], size: number): string {
  const drive = hostGadget()?.drives.find(d => d.type === type);
  if (!drive) return "";
  return remoteHostExec(
    `sudo -n blockdev --flushbufs /dev/${drive.name} 2>/dev/null; sudo -n dd if=/dev/${drive.name} bs=${size} count=1 status=none 2>/dev/null | sha256sum | cut -d" " -f1`,
  ).trim();
}

test("with OS Services on, disk and CD-ROM mounts keep the KVM's USB device and the host reads each image", async () => {
  test.setTimeout(240_000);
  const stamp = Date.now();
  const drives: { mode: string; type: HostDrive["type"]; filename: string }[] = [
    { mode: "Disk", type: "disk", filename: `e2e-two-drives-${stamp}.img` },
    { mode: "CDROM", type: "rom", filename: `e2e-two-drives-${stamp}.iso` },
  ];
  const images = drives.map(image => {
    const data = randomBytes(1024 * 1024);
    return { ...image, data, sha256: createHash("sha256").update(data).digest("hex") };
  });

  await setEnabled(true);
  await waitForInterface(true);
  await callJsonRpc(page, "unmountImage", {}, 30_000);
  try {
    for (const image of images) await uploadImage(image.filename, image.data);
    for (const image of [images[0], images[1], images[0], images[1]]) {
      await callJsonRpc(page, "unmountImage", {}, 30_000);
      expect((await waitForKeyboardReady(agent!, page, 30_000)).length).toBeGreaterThan(0);
      await waitForInterface(true);
      await expect
        .poll(
          () =>
            hostGadget()
              ?.drives.map(d => `${d.type}@${d.lun}`)
              .sort(),
          {
            timeout: 30_000,
            intervals: [1000],
          },
        )
        .toEqual(["disk@1", "rom@0"]);
      const before = hostGadget()!;

      await callJsonRpc(page, "mountWithStorage", { filename: image.filename, mode: image.mode });
      await expect
        .poll(() => hostDriveHash(image.type, image.data.length), {
          message: `the host reads the ${image.mode} image`,
          timeout: 30_000,
          intervals: [1000],
        })
        .toBe(image.sha256);

      const after = hostGadget();
      expect(after?.devnum, `the host keeps the KVM across the ${image.mode} mount`).toBe(
        before.devnum,
      );
      expect(after?.interfaces).toContain(OS_SERVICES_INTERFACE);
      expect((await waitForKeyboardReady(agent!, page, 30_000)).length).toBeGreaterThan(0);
    }
  } finally {
    await callJsonRpc(page, "unmountImage", {}, 30_000);
    for (const image of images) {
      await callJsonRpc(page, "deleteStorageFile", { filename: image.filename }).catch(
        () => undefined,
      );
    }
  }
});
