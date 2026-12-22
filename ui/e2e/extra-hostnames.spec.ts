import { test, expect, type Page } from "@playwright/test";

import { callJsonRpc, ensureLocalAuthMode, waitForWebRTCReady } from "./helpers";

async function statusUnder(page: Page, host: string): Promise<number> {
  const res = await page.request.get(`${process.env.JETKVM_URL}/device/status`, {
    headers: { Host: host },
  });
  return res.status();
}

test("other names for the KVM are stored from the access settings and work at once", async ({
  page,
}) => {
  test.setTimeout(90_000);
  await ensureLocalAuthMode(page, { mode: "noPassword" });
  await waitForWebRTCReady(page);
  const original = (await callJsonRpc(page, "getExtraHostnames")) as string[];
  try {
    await callJsonRpc(page, "setExtraHostnames", { hostnames: [] });
    expect(await statusUnder(page, "kvm.lab.example")).toBe(421);

    await page.goto("/settings/access");
    await waitForWebRTCReady(page);
    const names = page.getByPlaceholder("kvm.example.lan");
    await names.fill("KVM.Lab.Example\n\n rack-3 ");
    await page.getByRole("button", { name: "Save names", exact: true }).click();
    await expect(names).toHaveValue("kvm.lab.example\nrack-3");
    expect(await callJsonRpc(page, "getExtraHostnames")).toEqual(["kvm.lab.example", "rack-3"]);
    expect(await statusUnder(page, "kvm.lab.example")).toBe(200);
    expect(await statusUnder(page, "RACK-3:80")).toBe(200);

    await names.fill("kvm.lab.example\nbad_name");
    await page.getByRole("button", { name: "Save names", exact: true }).click();
    await expect(page.getByText(/"bad_name" is not a valid name/)).toBeVisible();
    expect(await callJsonRpc(page, "getExtraHostnames")).toEqual(["kvm.lab.example", "rack-3"]);

    await page.reload();
    await waitForWebRTCReady(page);
    await expect(names).toHaveValue("kvm.lab.example\nrack-3");
  } finally {
    await callJsonRpc(page, "setExtraHostnames", { hostnames: original });
  }
});
