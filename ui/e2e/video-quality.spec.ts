import { test, expect, type Page } from "@playwright/test";

import { callJsonRpc, ensureRpcReady, waitForVideoStream, wakeDisplay } from "./helpers";

async function longestFrameGap(page: Page, change: () => Promise<unknown>): Promise<number> {
  await page.evaluate(() => {
    const video = window.__kvmTestHooks!._getVideoElement!()!;
    const watch = { last: performance.now(), longest: 0, running: true };
    (window as unknown as { __frameGap: typeof watch }).__frameGap = watch;
    const onFrame = () => {
      const now = performance.now();
      watch.longest = Math.max(watch.longest, now - watch.last);
      watch.last = now;
      if (watch.running) video.requestVideoFrameCallback(onFrame);
    };
    video.requestVideoFrameCallback(onFrame);
  });
  await change();
  await page.waitForTimeout(3000);
  return page.evaluate(() => {
    const watch = (window as unknown as { __frameGap: { longest: number; running: boolean } })
      .__frameGap;
    watch.running = false;
    return watch.longest;
  });
}

test("Auto quality is offered and stored, and quality changes keep the stream", async ({
  page,
}) => {
  test.setTimeout(120000);
  await page.goto("/", { waitUntil: "networkidle" });
  await ensureRpcReady(page);
  const devicePath = new URL(page.url()).pathname.replace(/\/$/, "");
  const original = await callJsonRpc(page, "getStreamQualityFactor");

  await page.goto(`${devicePath}/settings/video`, { waitUntil: "networkidle" });
  const quality = page.locator("select").filter({ has: page.locator('option[value="0.5"]') });
  await quality.selectOption("0");
  await page.reload({ waitUntil: "networkidle" });
  await expect(quality).toHaveValue("0");
  expect(await callJsonRpc(page, "getStreamQualityFactor")).toBe(0);

  await page.goto(devicePath || "/", { waitUntil: "networkidle" });
  await ensureRpcReady(page);
  await wakeDisplay(page);
  await waitForVideoStream(page);
  for (const factor of [1, 0.1, 0]) {
    const gap = await longestFrameGap(page, () =>
      callJsonRpc(page, "setStreamQualityFactor", { factor }),
    );
    expect(gap, `longest time without a frame after a change to ${factor}`).toBeLessThan(500);
  }

  await expect(callJsonRpc(page, "setStreamQualityFactor", { factor: 2 })).rejects.toThrow();
  await callJsonRpc(page, "setStreamQualityFactor", { factor: original });
});
