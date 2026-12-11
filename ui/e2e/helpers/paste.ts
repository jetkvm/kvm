import { expect, type Locator, type Page } from "@playwright/test";

export function pasteField(page: Page): Locator {
  return page.locator('textarea[rows="4"]');
}

export async function openPasteModal(page: Page): Promise<void> {
  await page.getByRole("button", { name: "Paste text" }).click();
  await expect(pasteField(page)).toBeVisible();
}

export async function closePasteModal(page: Page): Promise<void> {
  await page.getByRole("button", { name: "Paste text" }).click();
  await expect(pasteField(page)).toHaveCount(0);
}

export async function startPaste(page: Page, text: string): Promise<Locator> {
  await openPasteModal(page);
  await pasteField(page).fill(text, { timeout: 5_000 });
  const confirm = page.getByRole("button", { name: "Confirm Paste" });
  await expect(confirm).toBeEnabled();
  await confirm.click();
  return confirm;
}
