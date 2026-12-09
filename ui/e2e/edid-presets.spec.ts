import { test, expect } from "@playwright/test";

import {
  callJsonRpc,
  ensureLocalAuthMode,
  openSelect,
  selectOption,
  waitForWebRTCReady,
} from "./helpers";

// The device reports the EDID presets it offers; the video settings page lists
// exactly those presets and applies the one picked. Custom EDID is tested in
// edid-custom.spec.ts.

interface EDIDPreset {
  name: string;
  edid: string;
}

test("video settings lists the device's EDID presets and applies one", async ({ page }) => {
  test.setTimeout(90_000);

  await page.goto("/");
  await page.waitForLoadState("networkidle");
  await ensureLocalAuthMode(page, { mode: "noPassword" });
  await waitForWebRTCReady(page);

  const presets = (await callJsonRpc(page, "getEDIDPresets")) as EDIDPreset[];
  expect(presets.length).toBeGreaterThan(1);
  const original = (await callJsonRpc(page, "getEDID")) as string;

  try {
    await page.goto("/settings/video");
    await page.waitForLoadState("networkidle");
    await waitForWebRTCReady(page);

    const select = page.getByTestId("edid-select");
    await expect(select).toBeVisible();
    await expect(select).toBeEnabled();
    const list = await openSelect(select);
    await expect(list.locator('[role="option"]:not([data-value="custom"])')).toHaveText(
      presets.map(p => p.name),
    );
    await page.keyboard.press("Escape");

    const target = presets.find(p => p.edid.toLowerCase() !== original.toLowerCase())!;
    await selectOption(select, { label: target.name });

    await expect
      .poll(async () => ((await callJsonRpc(page, "getEDID")) as string).toLowerCase(), {
        timeout: 15_000,
      })
      .toBe(target.edid.toLowerCase());
    await expect(select).toHaveAttribute("data-value", target.edid);
  } finally {
    await callJsonRpc(page, "setEDID", { edid: original });
  }
});
