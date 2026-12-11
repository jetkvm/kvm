import { test, expect } from "@playwright/test";
import { ensureRpcReady, waitForVideoDimensions, waitForVideoStream, wakeDisplay } from "./helpers";

test("Actual size keeps its pixel dimensions and Fit preserves the picture ratio", async ({
  page,
}) => {
  test.setTimeout(120000);
  await page.goto("/", { waitUntil: "networkidle" });
  await ensureRpcReady(page);
  const devicePath = new URL(page.url()).pathname.replace(/\/$/, "");
  const video = page.locator("video");
  const scaling = page.locator("select").filter({ has: page.locator('option[value="actual"]') });
  const clientSize = () => video.evaluate(v => [v.clientWidth, v.clientHeight]);
  const pictureRatioError = () =>
    video.evaluate(v => Math.abs(v.clientWidth / v.clientHeight - v.videoWidth / v.videoHeight));
  const insideContainer = () =>
    video.evaluate(v => {
      const inner = v.getBoundingClientRect();
      const outer = v.parentElement!.getBoundingClientRect();
      return (
        inner.left >= outer.left - 1 &&
        inner.top >= outer.top - 1 &&
        inner.right <= outer.right + 1 &&
        inner.bottom <= outer.bottom + 1
      );
    });
  const openVideo = async () => {
    await page.goto(devicePath || "/", { waitUntil: "networkidle" });
    await ensureRpcReady(page);
    await wakeDisplay(page);
    await waitForVideoStream(page);
    return waitForVideoDimensions(page);
  };

  const { width, height } = await openVideo();
  const ratio = await page.evaluate(() => window.devicePixelRatio);
  const actualSize = [Math.round(width / ratio), Math.round(height / ratio)];
  await page.setViewportSize({ width: actualSize[0] + 400, height: actualSize[1] + 600 });

  await page.goto(`${devicePath}/settings/video`, { waitUntil: "networkidle" });
  await scaling.selectOption("actual");
  await page.reload({ waitUntil: "networkidle" });
  await expect(scaling).toHaveValue("actual");

  await openVideo();
  await expect.poll(clientSize).toEqual(actualSize);

  await page.setViewportSize({
    width: Math.max(320, Math.floor(actualSize[0] / 2)),
    height: actualSize[1] + 600,
  });
  await expect.poll(clientSize).toEqual(actualSize);

  await page.setViewportSize({ width: actualSize[0] + 400, height: actualSize[1] + 600 });
  await page.goto(`${devicePath}/settings/video`, { waitUntil: "networkidle" });
  await scaling.selectOption("fit");
  await openVideo();
  await page.setViewportSize({ width: 1400, height: 650 });
  await expect.poll(insideContainer).toBe(true);
  await expect.poll(pictureRatioError).toBeLessThan(0.01);

  // Release in a margin around the fitted picture. The video must receive
  // it so the host does not keep the mouse button pressed.
  await video.evaluate(v => {
    v.dataset.releaseButtons = "pending";
    v.addEventListener(
      "pointerup",
      e => {
        v.dataset.releaseButtons = String(e.buttons);
      },
      { once: true },
    );
  });
  const points = await video.evaluate(v => {
    const picture = v.getBoundingClientRect();
    const box = v.parentElement!.getBoundingClientRect();
    const start = { x: picture.left + picture.width / 2, y: picture.top + picture.height / 2 };
    let end;
    if (picture.left - box.left > 4) {
      end = { x: box.left + 2, y: start.y };
    } else if (picture.top - box.top > 4) {
      end = { x: start.x, y: box.top + 2 };
    } else {
      throw new Error("Expected a margin outside the fitted picture for the drag test");
    }
    return { start, end };
  });
  await page.mouse.move(points.start.x, points.start.y);
  await page.mouse.down();
  await page.mouse.move(points.end.x, points.end.y);
  await page.mouse.up();
  await expect(video).toHaveAttribute("data-release-buttons", "0");
});
