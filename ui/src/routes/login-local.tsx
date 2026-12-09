import { useState } from "react";
import { Form, redirect, useActionData, useLoaderData, useSearchParams } from "react-router";
import type { ActionFunction, ActionFunctionArgs, LoaderFunction } from "react-router";
import { EyeIcon } from "@phosphor-icons/react/Eye";
import { EyeSlashIcon } from "@phosphor-icons/react/EyeSlash";

import { Button } from "@components/Button";
import ExtLink from "@components/ExtLink";
import Fieldset from "@components/Fieldset";
import { FlowPage } from "@components/FlowPage";
import { InputFieldWithLabel } from "@components/InputField";
import { DeviceStatus } from "@routes/welcome-local";
import { DEVICE_API } from "@/ui.config";
import api from "@/api";
import { m } from "@localizations/messages.js";

const loader: LoaderFunction = async () => {
  const res = await api
    .GET(`${DEVICE_API}/device/status`)
    .then(res => res.json() as Promise<DeviceStatus>);

  if (!res.isSetup) return redirect("/welcome");

  const deviceRes = await api.GET(`${DEVICE_API}/device`);
  if (deviceRes.ok) return redirect("/");
  return res;
};

const action: ActionFunction = async ({ request }: ActionFunctionArgs) => {
  const formData = await request.formData();
  const password = formData.get("password");

  try {
    const response = await api.POST(`${DEVICE_API}/auth/login-local`, {
      password,
    });

    if (response.ok) {
      return redirect("/");
    } else if (response.status === 429) {
      // Rate limited - extract retry time from response
      const data = await response.json();
      const retryAfter = data.retry_after || 60;
      const minutes = Math.ceil(retryAfter / 60);
      return { error: m.local_auth_error_rate_limited({ minutes: minutes.toString() }) };
    } else {
      return { error: m.invalid_password() };
    }
  } catch (error) {
    console.error(error);
    return { error: m.login_error() };
  }
};

export default function LoginLocalRoute() {
  const { sku } = useLoaderData() as DeviceStatus;
  const actionData = useActionData() as { error?: string } | undefined;
  const [showPassword, setShowPassword] = useState(false);
  const [searchParams] = useSearchParams();
  const sessionExpired = searchParams.get("reason") === "session_expired";

  return (
    <FlowPage
      title={m.login_welcome_back()}
      sku={sku ?? "jetkvm"}
      description={m.login_enter_password_description()}
      footer={
        <ExtLink
          href="https://jetkvm.com/docs/networking/local-access#reset-password"
          className="hover:underline"
        >
          {m.login_forgot_password()}
        </ExtLink>
      }
    >
      {sessionExpired && (
        <p className="text-[13px] font-medium text-amber-700 dark:text-amber-400">
          {m.login_session_expired()}
        </p>
      )}
      <Fieldset>
        <Form method="POST" className="space-y-4">
          <InputFieldWithLabel
            label={m.login_password_label()}
            type={showPassword ? "text" : "password"}
            name="password"
            autoComplete="current-password"
            placeholder={m.login_enter_password()}
            size="LG"
            autoFocus
            error={actionData?.error}
            TrailingElm={
              <div
                onClick={() => setShowPassword(!showPassword)}
                className="pointer-events-auto cursor-pointer text-ink-subtle"
                role="switch"
                aria-checked={showPassword}
              >
                {showPassword ? (
                  <EyeIcon className="size-4" />
                ) : (
                  <EyeSlashIcon className="size-4" />
                )}
              </div>
            }
          />
          <Button
            size="LG"
            theme="primary"
            fullWidth
            textAlign="center"
            type="submit"
            text={m.log_in()}
          />
        </Form>
      </Fieldset>
    </FlowPage>
  );
}

LoginLocalRoute.loader = loader;
LoginLocalRoute.action = action;
