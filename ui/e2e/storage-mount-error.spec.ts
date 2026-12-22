import { test, expect } from "@playwright/test";

import { callJsonRpc, ensureNoPasswordViaAPI, ensureRpcReady } from "./helpers";

// A failed storage mount must leave its error on screen. The image is deleted
// after the popover lists it, so the device refuses the mount.
test("a failed storage mount shows the mount error", async ({ page }) => {
  const filename = `e2e-mount-error-${Date.now()}.img`;
  await ensureNoPasswordViaAPI();
  await ensureRpcReady(page, { navigateFirst: true });
  await callJsonRpc(page, "unmountImage").catch(() => undefined);
  const start = (await callJsonRpc(page, "startStorageFileUpload", {
    filename,
    size: 512,
  })) as { dataChannel: string };
  const upload = await page.request.post(
    `/storage/upload?uploadId=${encodeURIComponent(start.dataChannel)}`,
    { data: Buffer.alloc(512) },
  );
  expect(upload.status()).toBe(200);

  try {
    await page.getByRole("button", { name: "Virtual media" }).click();
    const media = page.getByRole("dialog", { name: "Virtual media" });
    const file = media.getByRole("listitem").filter({ hasText: filename });
    await expect(file).toBeVisible();
    await callJsonRpc(page, "deleteStorageFile", { filename });
    await file.getByRole("button", { name: "Mount", exact: true }).click();

    // The error must outlast the state sync that follows the reply.
    const error = media.getByRole("alert");
    await expect(error).toBeVisible();
    await page.waitForTimeout(1_000);
    await expect(error).toBeVisible();
  } finally {
    await callJsonRpc(page, "deleteStorageFile", { filename }).catch(() => undefined);
  }
});
