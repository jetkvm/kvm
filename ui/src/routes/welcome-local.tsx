import { BrowserIcon } from "@phosphor-icons/react/Browser";
import { EyeIcon } from "@phosphor-icons/react/Eye";
import { EyeSlashIcon } from "@phosphor-icons/react/EyeSlash";
import { GlobeHemisphereWestIcon } from "@phosphor-icons/react/GlobeHemisphereWest";
import { PowerIcon } from "@phosphor-icons/react/Power";
import { useState } from "react";
import { Form, redirect, useActionData, useLoaderData } from "react-router";
import type { ActionFunction, ActionFunctionArgs, LoaderFunction } from "react-router";

import { Button, LinkButton } from "@components/Button";
import { FeatureTiles } from "@components/FeatureTiles";
import { FlowPage } from "@components/FlowPage";
import { InputFieldWithLabel } from "@components/InputField";
import { ThemeSwitch } from "@components/ThemeSwitch";
import api from "@/api";
import { DEVICE_API } from "@/ui.config";
import { m } from "@localizations/messages.js";
import {
  MAX_PASSWORD_LENGTH,
  MIN_PASSWORD_LENGTH,
} from "@routes/devices.$id.settings.access.local-auth";

export interface DeviceStatus {
  isSetup: boolean;
  sku?: string;
}

const loader: LoaderFunction = async () => {
  const res = await api
    .GET(`${DEVICE_API}/device/status`)
    .then(res => res.json() as Promise<DeviceStatus>);

  if (res.isSetup) return redirect("/login-local");
  return res;
};

const action: ActionFunction = async ({ request }: ActionFunctionArgs) => {
  const formData = await request.formData();
  const password = formData.get("password") as string;
  const setup =
    formData.get("intent") === "noPassword"
      ? { localAuthMode: "noPassword" }
      : { localAuthMode: "password", password };

  if (setup.localAuthMode === "password") {
    if (!password || password.length < MIN_PASSWORD_LENGTH) {
      return { error: m.local_auth_error_password_too_short() };
    }
    if (password.length > MAX_PASSWORD_LENGTH) {
      return { error: m.local_auth_error_password_too_long() };
    }
  }

  try {
    const response = await api.POST(`${DEVICE_API}/device/setup`, setup);
    if (response.ok) return redirect("/welcome/name");
    return { error: m.auth_mode_local_password_failed_set({ error: response.statusText }) };
  } catch (error) {
    return { error: m.auth_mode_local_password_failed_set({ error: String(error) }) };
  }
};

export default function WelcomeRoute() {
  const { sku } = useLoaderData() as DeviceStatus;

  return (
    <FlowPage
      title={m.welcome_to_jetkvm()}
      description={m.welcome_to_jetkvm_description()}
      sku={sku ?? "jetkvm"}
      action={<ThemeSwitch />}
      intro
    >
      <div>
        <LinkButton
          to="/welcome/password"
          size="LG"
          theme="primary"
          fullWidth
          textAlign="center"
          text={m.jetkvm_setup()}
        />
      </div>
      <div className="pt-4">
        <FeatureTiles
          features={[
            {
              icon: PowerIcon,
              title: m.welcome_feature_bios_title(),
              description: m.welcome_feature_bios_description(),
            },
            {
              icon: BrowserIcon,
              title: m.welcome_feature_browser_title(),
              description: m.welcome_feature_browser_description(),
            },
            {
              icon: GlobeHemisphereWestIcon,
              title: m.welcome_feature_anywhere_title(),
              description: m.welcome_feature_anywhere_description(),
            },
          ]}
        />
      </div>
    </FlowPage>
  );
}

WelcomeRoute.loader = loader;

export function WelcomePasswordRoute() {
  const { sku } = useLoaderData() as DeviceStatus;
  const actionData = useActionData() as { error?: string } | undefined;
  const [showPassword, setShowPassword] = useState(false);

  return (
    <FlowPage
      title={m.welcome_password_title()}
      description={m.welcome_password_description()}
      step={{ current: 0, total: 4 }}
      sku={sku ?? "jetkvm"}
      action={<ThemeSwitch />}
    >
      <Form method="POST" className="space-y-4">
        <InputFieldWithLabel
          size="LG"
          label={m.auth_mode_local_password()}
          type={showPassword ? "text" : "password"}
          name="password"
          placeholder={m.auth_mode_local_password_set_label()}
          autoComplete="new-password"
          autoFocus
          error={actionData?.error}
          TrailingElm={
            <div
              onClick={() => setShowPassword(!showPassword)}
              className="pointer-events-auto cursor-pointer text-ink-subtle"
              role="switch"
              aria-checked={showPassword}
            >
              {showPassword ? <EyeIcon className="size-4" /> : <EyeSlashIcon className="size-4" />}
            </div>
          }
        />
        <div className="flex flex-col items-center gap-2">
          <Button
            size="LG"
            theme="primary"
            fullWidth
            textAlign="center"
            type="submit"
            text={m.continue()}
          />
          <Button
            size="SM"
            theme="subtle"
            type="submit"
            name="intent"
            value="noPassword"
            text={m.welcome_no_password()}
          />
        </div>
      </Form>
    </FlowPage>
  );
}

WelcomePasswordRoute.loader = loader;
WelcomePasswordRoute.action = action;
