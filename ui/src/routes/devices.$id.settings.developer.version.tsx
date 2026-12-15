import { useEffect, useState } from "react";

import { Button, LinkButton } from "@components/Button";
import { CheckboxWithLabel } from "@components/Checkbox";
import { InputFieldWithLabel } from "@components/InputField";
import { Select } from "@components/Select";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { useDeviceStore } from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { JsonRpcError, JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import notifications from "@/notifications";
import { checkUpdateComponents, type UpdateComponents } from "@/utils/jsonrpc";
import { m } from "@localizations/messages.js";

export default function SettingsDeveloperVersionRoute() {
  const { send } = useJsonRpc();
  const { navigateTo } = useDeviceUiNavigation();
  const separateApp = useDeviceStore(state => state.appVersion) !== "";
  const [devChannel, setDevChannel] = useState(false);
  const [updateTarget, setUpdateTarget] = useState("app");
  const [appVersion, setAppVersion] = useState("");
  const [systemVersion, setSystemVersion] = useState("");
  const [resetConfig, setResetConfig] = useState(false);
  const [acknowledged, setAcknowledged] = useState(false);
  const [checking, setChecking] = useState(false);
  const target = separateApp ? updateTarget : "system";
  const wantsApp = target === "app" || target === "both";
  const wantsSystem = target === "system" || target === "both";

  useEffect(() => {
    send("getDevChannelState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setDevChannel(resp.result as boolean);
    });
  }, [send]);

  const fail = (error?: JsonRpcError | string) => {
    notifications.error(
      m.advanced_error_version_update({
        error:
          typeof error === "string" ? error : (error?.data ?? error?.message ?? m.unknown_error()),
      }),
      { duration: 15_000 },
    );
    setChecking(false);
  };

  const install = async () => {
    const components: UpdateComponents = {};
    if (wantsApp && appVersion) components.app = appVersion;
    if (wantsSystem && systemVersion) components.system = systemVersion;
    setChecking(true);
    let info;
    try {
      info = await checkUpdateComponents({ components }, devChannel);
    } catch (error: unknown) {
      fail(error as JsonRpcError);
      return;
    }

    const params = new URLSearchParams();
    if (components.app && info?.remote?.appVersion && info.appUpdateAvailable) {
      params.set("custom_app_version", info.remote.appVersion);
    }
    if (components.system && info?.remote?.systemVersion && info.systemUpdateAvailable) {
      params.set("custom_system_version", info.remote.systemVersion);
    }
    if (params.size === 0) {
      fail(info?.error ?? "No update available");
      return;
    }
    params.set("reset_config", resetConfig.toString());
    navigateTo(`/settings/general/update?${params.toString()}`);
  };

  return (
    <>
      <SettingsPageHeader
        title={m.advanced_version_update_title()}
        description={m.advanced_version_update_description()}
      />
      <SettingsSection>
        <div className="space-y-3">
          {separateApp && (
            <Select
              label={m.advanced_version_update_target_label()}
              options={[
                { value: "app", label: m.advanced_version_update_target_app() },
                { value: "system", label: m.advanced_version_update_target_system() },
                { value: "both", label: m.advanced_version_update_target_both() },
              ]}
              value={updateTarget}
              onChange={next => setUpdateTarget(next)}
            />
          )}
          {wantsApp && (
            <InputFieldWithLabel
              label={m.advanced_version_update_app_label()}
              placeholder="0.4.9"
              value={appVersion}
              onChange={e => setAppVersion(e.target.value)}
            />
          )}
          {wantsSystem && (
            <InputFieldWithLabel
              label={m.advanced_version_update_system_label()}
              placeholder="0.4.9"
              value={systemVersion}
              onChange={e => setSystemVersion(e.target.value)}
            />
          )}
          {separateApp && (
            <p className="text-xs leading-5 text-ink-subtle">
              {m.advanced_version_update_helper()}{" "}
              <a
                href="https://github.com/jetkvm/kvm/releases"
                target="_blank"
                rel="noopener noreferrer"
                className="font-medium text-accent-ink hover:underline"
              >
                {m.advanced_version_update_github_link()}
              </a>
            </p>
          )}
        </div>
        <div className="space-y-3">
          <CheckboxWithLabel
            label={m.advanced_version_update_reset_config_label()}
            description={m.advanced_version_update_reset_config_description()}
            checked={resetConfig}
            onChange={e => setResetConfig(e.target.checked)}
          />
          <CheckboxWithLabel
            label={m.advanced_version_change_acknowledged_label()}
            checked={acknowledged}
            onChange={e => setAcknowledged(e.target.checked)}
          />
        </div>
      </SettingsSection>
      <div className="flex items-center gap-x-2">
        <Button
          size="SM"
          theme="primary"
          text={m.advanced_version_update_button()}
          disabled={
            (wantsApp && !appVersion) ||
            (wantsSystem && !systemVersion) ||
            !acknowledged ||
            checking
          }
          loading={checking}
          onClick={install}
        />
        <LinkButton size="SM" theme="blank" text={m.back()} to=".." />
      </div>
    </>
  );
}
