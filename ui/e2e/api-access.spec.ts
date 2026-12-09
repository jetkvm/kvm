import { test, expect, APIRequestContext, Page } from "@playwright/test";

import {
  callJsonRpc,
  dismissSessionTakeoverDialog,
  ensureLocalAuthMode,
  waitForWebRTCReady,
} from "./helpers";

interface ApiAccess {
  enabled: boolean;
  personControl: boolean;
  tokens: { id: string; name: string }[];
}

interface ApiReply {
  status: number;
  body: { result?: unknown; error?: { code: number; message: string } };
}

const ERR_UNAUTHORIZED = -32001;
const ERR_FORBIDDEN = -32002;
const ERR_DISABLED = -32004;
const ERR_HUMAN_INPUT = -32005;

async function post(
  request: APIRequestContext,
  path: string,
  token: string,
  method: string,
  params?: Record<string, unknown>,
): Promise<ApiReply> {
  const response = await request.post(path, {
    headers: { Authorization: `Bearer ${token}` },
    data: { jsonrpc: "2.0", id: 1, method, params },
  });
  return { status: response.status(), body: await response.json() };
}

function jpegSize(image: Buffer): { width: number; height: number } {
  for (let at = 2; at + 9 < image.length; at += 2 + image.readUInt16BE(at + 2)) {
    const marker = image[at + 1];
    if (marker >= 0xc0 && marker <= 0xc3) {
      return { width: image.readUInt16BE(at + 7), height: image.readUInt16BE(at + 5) };
    }
  }
  throw new Error("The image has no JPEG frame header.");
}

async function openDevice(page: Page): Promise<ApiAccess> {
  await page.goto("/");
  await page.waitForLoadState("networkidle");
  await ensureLocalAuthMode(page, { mode: "noPassword" });
  await dismissSessionTakeoverDialog(page);
  await waitForWebRTCReady(page);
  return (await callJsonRpc(page, "getApiAccess")) as ApiAccess;
}

async function restore(page: Page, original: ApiAccess, names: string[]): Promise<void> {
  const now = (await callJsonRpc(page, "getApiAccess")) as ApiAccess;
  for (const token of now.tokens.filter(t => names.includes(t.name))) {
    await callJsonRpc(page, "revokeApiToken", { id: token.id });
  }
  await callJsonRpc(page, "setApiAccessEnabled", { enabled: original.enabled });
}

test.describe("Agents and API access", () => {
  test("a token from the settings page works until a person revokes it", async ({
    page,
    request,
  }) => {
    const name = `e2e-settings-${Date.now()}`;
    const original = await openDevice(page);
    const deviceId = await callJsonRpc(page, "getDeviceID");

    try {
      await callJsonRpc(page, "setApiAccessEnabled", { enabled: false });

      await test.step("calls are refused while access is off", async () => {
        const reply = await post(request, "/api/rpc", "jk_none", "getDeviceID");
        expect(reply.status).toBe(403);
        expect(reply.body.error?.code).toBe(ERR_DISABLED);
      });

      let secret = "";
      await test.step("a person turns access on and creates a Control token", async () => {
        await page.goto("/settings/access/agents");
        await dismissSessionTakeoverDialog(page);
        const allow = page
          .locator("label", { hasText: "Allow agents and API access" })
          .getByRole("checkbox");
        await allow.click();
        await expect(allow).toBeChecked();
        await page.getByRole("button", { name: "Create API token" }).first().click();
        await page.getByRole("button", { name: /^Control/ }).click();
        await page.getByRole("button", { name: "Continue" }).click();
        await page.getByPlaceholder("backup-script").fill(name);
        await page.getByRole("button", { name: "Create token" }).click();

        const shown = page.getByText(/jk_[0-9a-f]{48}/).first();
        await expect(shown).toBeVisible();
        secret = (await shown.textContent())?.match(/jk_[0-9a-f]{48}/)?.[0] ?? "";
        expect(secret).not.toBe("");
        await page.getByRole("button", { name: "Done" }).click();
        await expect(page.getByText(name, { exact: true })).toBeVisible();
      });

      await test.step("the token reads the same device as the web UI", async () => {
        const reply = await post(request, "/api/rpc", secret, "getDeviceID");
        expect(reply.status).toBe(200);
        expect(reply.body.result).toBe(deviceId);
      });

      await test.step("a token cannot create a token", async () => {
        const reply = await post(request, "/api/rpc", secret, "createApiToken", {
          name: `${name}-child`,
          role: "admin",
          client: "api",
        });
        expect(reply.status).toBe(403);
        expect(reply.body.error?.code).toBe(ERR_FORBIDDEN);
        const access = (await callJsonRpc(page, "getApiAccess")) as ApiAccess;
        expect(access.tokens.map(t => t.name)).not.toContain(`${name}-child`);
      });

      await test.step("the agent gets the tools of the Control role only", async () => {
        const reply = await post(request, "/api/mcp", secret, "tools/list");
        expect(reply.status).toBe(200);
        const tools = (reply.body.result as { tools: { name: string }[] }).tools.map(t => t.name);
        expect(tools).toContain("screenshot");
        expect(tools).toContain("click");
        expect(tools).not.toContain("call_method");
      });

      await test.step("a person revokes the token", async () => {
        const row = page
          .locator("div")
          .filter({ has: page.getByText(name, { exact: true }) })
          .filter({ has: page.getByRole("button", { name: "Revoke" }) })
          .last();
        await row.getByRole("button", { name: "Revoke" }).click();
        await expect(page.getByText(`Revoke ${name}?`)).toBeVisible();
        await page.getByRole("button", { name: "Revoke" }).last().click();
        await expect(page.getByText(name, { exact: true })).toBeHidden();

        const reply = await post(request, "/api/rpc", secret, "getDeviceID");
        expect(reply.status).toBe(401);
        expect(reply.body.error?.code).toBe(ERR_UNAUTHORIZED);
      });
    } finally {
      await restore(page, original, [name, `${name}-child`]);
    }
  });

  test("a person sees a screenshot call and can take control", async ({ page, request }) => {
    const name = `e2e-control-${Date.now()}`;
    const original = await openDevice(page);
    const releaseKeys = { modifier: 0, keys: [0, 0, 0, 0, 0, 0] };

    try {
      await callJsonRpc(page, "setApiAccessEnabled", { enabled: true });
      const created = (await callJsonRpc(page, "createApiToken", {
        name,
        role: "control",
        client: "api",
      })) as { token: string };
      const auth = { Authorization: `Bearer ${created.token}` };

      const shot = await request.get("/api/screenshot", { headers: auth });
      test.skip(shot.status() === 503, "The connected computer sends no picture.");
      expect(shot.status()).toBe(200);
      expect(shot.headers()["content-type"]).toBe("image/jpeg");
      const whole = jpegSize(await shot.body());
      expect(whole.width).toBeLessThanOrEqual(1280);
      expect(whole.height).toBeLessThanOrEqual(720);

      const quarter = { width: Math.floor(whole.width / 4), height: Math.floor(whole.height / 4) };
      const part = await request.get(
        `/api/screenshot?region=0,0,${quarter.width},${quarter.height}`,
        { headers: auth },
      );
      expect(part.status()).toBe(200);
      expect(jpegSize(await part.body()).width).toBeGreaterThanOrEqual(quarter.width);

      const outside = await request.get(`/api/screenshot?region=0,0,${whole.width + 2},10`, {
        headers: auth,
      });
      expect(outside.status()).toBe(400);

      await expect(page.getByText(`Token has control · ${name}`)).toBeVisible();

      await page.getByRole("button", { name: "Take control" }).click();
      await expect(page.getByText("You have control")).toBeVisible();
      const refused = await post(request, "/api/rpc", created.token, "keyboardReport", releaseKeys);
      expect(refused.status).toBe(409);
      expect(refused.body.error?.code).toBe(ERR_HUMAN_INPUT);
      expect(refused.body.error?.message).toContain("A person has control");
      const controlShot = await request.get("/api/screenshot", { headers: auth });
      expect(controlShot.status()).toBe(200);
      const read = await post(request, "/api/rpc", created.token, "getDeviceID");
      expect(read.status).toBe(200);
      expect(((await callJsonRpc(page, "getApiAccess")) as ApiAccess).personControl).toBe(true);

      await page.getByRole("button", { name: "Resume" }).click();
      await expect(page.getByText("You have control")).toBeHidden();
      await expect
        .poll(
          async () =>
            (await post(request, "/api/rpc", created.token, "keyboardReport", releaseKeys)).status,
          { timeout: 10_000 },
        )
        .toBe(200);
      expect(((await callJsonRpc(page, "getApiAccess")) as ApiAccess).personControl).toBe(false);
    } finally {
      await restore(page, original, [name]);
    }
  });
});
