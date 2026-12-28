import { expect, type Locator } from "@playwright/test";

export async function openSelect(trigger: Locator) {
  await trigger.click();
  await expect(trigger).toHaveAttribute("aria-controls", /.+/);
  const id = await trigger.getAttribute("aria-controls");
  return trigger.page().locator(`[role="listbox"][id=${JSON.stringify(id)}]`);
}

export async function selectOption(trigger: Locator, option: string | { label: string }) {
  const list = await openSelect(trigger);
  const item =
    typeof option === "string"
      ? list.locator(`[role="option"][data-value=${JSON.stringify(option)}]`)
      : list.getByRole("option", { name: option.label, exact: true });
  await item.click();
}
