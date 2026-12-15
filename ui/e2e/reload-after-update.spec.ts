import { test, expect, type Page } from "@playwright/test";

import { ensureLocalAuthMode, waitForWebRTCReady } from "./helpers";

const SETTINGS_CHUNK = /\/devices\._id\.settings-[\w-]+\.js$/;

async function start(page: Page) {
  await page.goto("/");
  await page.waitForLoadState("networkidle");
  await ensureLocalAuthMode(page, { mode: "noPassword" });
  await page.goto("/");
  await page.waitForLoadState("networkidle");
  await waitForWebRTCReady(page);
}

async function failSettingsChunk(
  page: Page,
  { missingInNewBuild }: { missingInNewBuild: boolean },
) {
  const state = { reloads: 0 };
  await page.route(
    url => url.pathname.startsWith("/settings"),
    route => {
      if (route.request().isNavigationRequest()) state.reloads++;
      return route.continue();
    },
  );
  await page.route(SETTINGS_CHUNK, route =>
    state.reloads > 0 && !missingInNewBuild ? route.continue() : route.fulfill({ status: 404 }),
  );
  return state;
}

test.describe("Reload after a firmware update", () => {
  test("a tab from an older build reloads once and opens the page", async ({ page }) => {
    await start(page);
    const state = await failSettingsChunk(page, { missingInNewBuild: false });

    await page.getByRole("button", { name: "Settings" }).click();

    await expect(
      page.getByRole("link", { name: "Back to KVM" }).filter({ visible: true }),
    ).toBeVisible({ timeout: 30000 });
    expect(state.reloads).toBe(1);
  });

  test("a chunk that the current build lacks too shows the error after one reload", async ({
    page,
  }) => {
    await start(page);
    const state = await failSettingsChunk(page, { missingInNewBuild: true });

    await page.getByRole("button", { name: "Settings" }).click();

    await expect.poll(() => state.reloads, { timeout: 30000 }).toBe(1);
    await expect(page.getByText("Oh no!")).toBeVisible({ timeout: 30000 });
    await page.waitForTimeout(3000);
    expect(state.reloads).toBe(1);
  });
});
