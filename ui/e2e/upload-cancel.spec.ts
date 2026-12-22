import { createHash, randomBytes } from "crypto";
import { mkdtempSync, writeFileSync } from "fs";
import { tmpdir } from "os";
import { join } from "path";

import { test, expect, type Locator, type Page } from "@playwright/test";

import {
  callJsonRpc,
  ensureNoPasswordViaAPI,
  ensureRpcReady,
  deviceShellAvailable,
  sshExec,
} from "./helpers";
import { expectHostImageHash } from "./helpers/storage-readback";

// Cancelling an upload has to stop the request that is streaming the file,
// not just reset the view. The device keeps the partial file for a resume,
// so the retry has to produce a byte-identical image.

const FILE_NAME = "e2e-upload-cancel.img";
const FILE_SIZE = 16 * 1024 * 1024;
const THROTTLED_UPLOAD_BYTES_PER_SEC = 2 * 1024 * 1024;

interface StorageFile {
  filename: string;
  size: number;
}

async function listImages(page: Page): Promise<StorageFile[]> {
  const result = (await callJsonRpc(page, "listStorageFiles")) as { files: StorageFile[] };
  return result.files;
}

// The partial file is listed under its .incomplete name until the upload
// completes. A failed call throws, so an RPC hiccup cannot pass as a stopped
// upload.
async function remoteSize(page: Page, name: string): Promise<number> {
  const files = await listImages(page);
  const file =
    files.find(f => f.filename === `${name}.incomplete`) ?? files.find(f => f.filename === name);
  return file?.size ?? 0;
}

async function deleteImage(page: Page, name: string): Promise<void> {
  for (const filename of [name, `${name}.incomplete`]) {
    try {
      await callJsonRpc(page, "deleteStorageFile", { filename });
    } catch {
      // not present
    }
  }
}

// Verify bytes either on the device or by reading its USB medium on the host.
async function expectImageMatches(page: Page, name: string, sha256: string, size: number) {
  if (await deviceShellAvailable()) {
    const remote = (
      await sshExec(`sha256sum /userdata/jetkvm/images/${name} | cut -d" " -f1`)
    ).trim();
    expect(remote, "image must be byte-identical").toBe(sha256);
    return;
  }
  await expectHostImageHash(page, name, size, sha256);
}

async function openVirtualMedia(page: Page): Promise<Locator> {
  await page.goto("/", { waitUntil: "networkidle" });
  await ensureRpcReady(page);
  await callJsonRpc(page, "unmountImage").catch(() => undefined);
  await page.getByRole("button", { name: "Virtual media" }).click();
  const media = page.getByRole("dialog", { name: "Virtual media" });
  await expect(media).toBeVisible();
  return media;
}

test.describe("Upload cancel and resume", () => {
  let localPath = "";
  let sha256 = "";

  test.beforeAll(async ({ browser }) => {
    await ensureNoPasswordViaAPI();
    const data = randomBytes(FILE_SIZE);
    localPath = join(mkdtempSync(join(tmpdir(), "jetkvm-e2e-")), FILE_NAME);
    writeFileSync(localPath, data);
    sha256 = createHash("sha256").update(data).digest("hex");
    const page = await browser.newPage();
    await ensureRpcReady(page, { navigateFirst: true });
    await deleteImage(page, FILE_NAME);
    await page.close();
  });

  test.afterAll(async ({ browser }) => {
    const page = await browser.newPage();
    await ensureRpcReady(page, { navigateFirst: true });
    await deleteImage(page, FILE_NAME);
    await page.close();
  });

  test("cancelling an upload stops the transfer, and a retry resumes it into a mountable image", async ({
    page,
  }) => {
    test.setTimeout(90_000);

    // Throttle the upload so Cancel lands while the request is streaming.
    const cdp = await page.context().newCDPSession(page);
    const throttle = (uploadThroughput: number) =>
      cdp.send("Network.emulateNetworkConditions", {
        offline: false,
        latency: 0,
        downloadThroughput: -1,
        uploadThroughput,
      });
    await throttle(THROTTLED_UPLOAD_BYTES_PER_SEC);

    let media = await openVirtualMedia(page);
    await media.locator('input[type="file"]').setInputFiles(localPath);
    const size = () => remoteSize(page, FILE_NAME);
    // Open-file metadata need not reflect streamed bytes until the writer
    // closes. Cancel while the browser shows an in-flight upload instead.
    const progress = media.getByRole("progressbar", { name: "Uploading…" });
    await expect
      .poll(async () => Number(await progress.getAttribute("aria-valuenow")), { timeout: 20_000 })
      .toBeGreaterThan(25);

    await media.getByRole("button", { name: "Cancel", exact: true }).click();

    // Before the fix the request kept streaming after Cancel.
    await page.waitForTimeout(1_000);
    const afterCancel = await size();
    await page.waitForTimeout(1_500);
    expect(afterCancel, "partial file must exist after Cancel").toBeGreaterThan(0);
    expect(await size(), "upload kept streaming after Cancel").toBe(afterCancel);
    expect(afterCancel, "cancelled upload must not complete").toBeLessThan(FILE_SIZE);

    await throttle(-1);
    media = await openVirtualMedia(page);
    const partial = media.getByRole("listitem").filter({ hasText: `${FILE_NAME}.incomplete` });
    const [chooser] = await Promise.all([
      page.waitForEvent("filechooser"),
      partial.getByRole("button", { name: "Resume", exact: true }).click(),
    ]);
    await chooser.setFiles(localPath);
    const row = (name: string) =>
      media.getByRole("listitem").filter({ has: page.getByTitle(name, { exact: true }) });
    await expect(
      row(FILE_NAME).getByRole("button", { name: "Mount", exact: true }),
      "the finished upload must be mountable without reopening the popover",
    ).toBeEnabled({ timeout: 40_000 });
    await expect(media.getByRole("progressbar", { name: "Uploading…" })).toHaveCount(0);
    await expect(row(`${FILE_NAME}.incomplete`)).toHaveCount(0);

    await expectImageMatches(page, FILE_NAME, sha256, FILE_SIZE);
  });
});

// A cancelled data channel closes gracefully and can still deliver buffered
// chunks after the user has retried. The device ends the old transfer when a
// new one starts for the same file, so only one writer is ever appending.
test("a second start for the same file supersedes the first", async ({ page }) => {
  test.setTimeout(60_000);

  const name = "e2e-upload-supersede.img";
  const data = randomBytes(1024 * 1024);
  const cleanup = () => deleteImage(page, name);

  await ensureNoPasswordViaAPI();
  await ensureRpcReady(page, { navigateFirst: true });
  await cleanup();
  try {
    const start = async () =>
      (await callJsonRpc(page, "startStorageFileUpload", {
        filename: name,
        size: data.length,
      })) as { dataChannel: string };
    const first = await start();
    const second = await start();
    expect(second.dataChannel, "a new start must invalidate the previous upload ID").not.toBe(
      first.dataChannel,
    );

    // Data for the first upload is rejected rather than appended beside the
    // second transfer's bytes.
    const stale = await page.request.post(
      `/storage/upload?uploadId=${encodeURIComponent(first.dataChannel)}`,
      { data: data.subarray(0, 4096) },
    );
    expect(stale.status(), "superseded upload must be rejected").toBe(404);

    const ok = await page.request.post(
      `/storage/upload?uploadId=${encodeURIComponent(second.dataChannel)}`,
      { data },
    );
    expect(ok.ok(), "second upload must complete").toBe(true);

    await expectImageMatches(
      page,
      name,
      createHash("sha256").update(data).digest("hex"),
      data.length,
    );
  } finally {
    await cleanup();
  }
});
