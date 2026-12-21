import { useCallback, useEffect, useState } from "react";

import { isOnDevice } from "@/main";
import notifications from "@/notifications";
import { Button } from "@components/Button";
import { CopyField } from "@components/CopyField";
import { InfoRow } from "@components/InfoRow";
import { InputFieldWithLabel } from "@components/InputField";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { StateLine } from "@components/StateLine";
import Switch from "@components/Switch";
import { useNetworkStateStore, type VncState, type VncViewer } from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { useVncState } from "@hooks/useVncState";
import { m } from "@localizations/messages.js";

const passwordMaxLength = 8;

function viewerDetail(viewer: VncViewer) {
  const picture = { h264: "H.264", jpeg: "JPEG", raw: m.vnc_viewer_uncompressed() }[viewer.mode];
  return `${picture} · ${viewer.encrypted ? m.vnc_viewer_encrypted() : m.vnc_viewer_not_encrypted()}`;
}

export default function SettingsAccessVncRoute() {
  const { state, refresh, apply, send } = useVncState();
  const { navigateTo } = useDeviceUiNavigation();
  const deviceAddress = useNetworkStateStore(network => network.ipv4_address);
  const [busy, setBusy] = useState<string | null>(null);
  const [password, setPassword] = useState("");
  const [passwordOpen, setPasswordOpen] = useState(false);
  const isBusy = busy !== null;

  const run = useCallback(
    async (action: string, method: string, params: object, onSuccess?: () => void) => {
      setBusy(action);
      const sent = await send(method, params, resp => {
        setBusy(null);
        if ("error" in resp) {
          const { data, message } = resp.error;
          notifications.error(
            m.vnc_update_failed({ error: typeof data === "string" ? data : message }),
          );
          refresh();
          return;
        }
        apply(resp.result as VncState);
        refresh();
        onSuccess?.();
      });
      if (!sent) setBusy(null);
    },
    [apply, refresh, send],
  );

  useEffect(() => setBusy(null), [refresh]);

  const closePassword = () => {
    setPassword("");
    setPasswordOpen(false);
  };

  if (state === null) {
    return <SettingsPageHeader title={m.vnc_title()} description={m.vnc_description()} />;
  }

  const hasPassword = state.devicePassword || state.vncPassword;
  const host = isOnDevice ? window.location.hostname : deviceAddress;
  const address =
    host &&
    (host.includes(":") && !host.startsWith("[")
      ? `[${host}]:${state.port}`
      : `${host}:${state.port}`);

  return (
    <>
      <SettingsPageHeader
        title={m.vnc_title()}
        description={m.vnc_description()}
        action={
          state.enabled &&
          !state.error && (
            <span className="rounded-full bg-green-100 px-2 py-0.5 text-xs font-medium text-green-700 dark:bg-green-900/30 dark:text-green-400">
              {state.viewers.length > 0 ? m.vnc_status_in_use() : m.vnc_status_on()}
            </span>
          )
        }
      />

      <SettingsSection>
        <SettingsItem
          title={m.vnc_enable_title()}
          description={m.vnc_enable_description({ port: state.port })}
        >
          <Switch
            aria-label={m.vnc_enable_title()}
            checked={state.enabled}
            disabled={isBusy || (!state.enabled && !hasPassword)}
            onChange={e => run("enable", "setVNCEnabled", { enabled: e.target.checked })}
          />
        </SettingsItem>
        {state.enabled && address && (
          <SettingsItem title={m.vnc_address()}>
            <CopyField value={address} testId="vnc-address-copy" />
          </SettingsItem>
        )}
      </SettingsSection>

      {state.error && (
        <p role="alert" className="px-1 text-[13px] leading-5 text-danger-ink">
          {m.vnc_start_failed({ error: state.error })}
        </p>
      )}

      <SettingsSection
        title={m.vnc_sign_in()}
        status={hasPassword ? undefined : m.vnc_needs_password()}
      >
        <SettingsItem
          title={m.vnc_device_password_title()}
          description={m.vnc_device_password_description()}
        >
          {state.devicePassword ? (
            <span className="text-[13px] leading-5">
              <StateLine tone="ok" label={m.vnc_ready()} testId="vnc-device-password" />
            </span>
          ) : (
            <Button
              size="SM"
              theme="light"
              type="button"
              text={m.vnc_set_password()}
              data-testid="vnc-set-device-password"
              onClick={() => navigateTo("../local-auth", { state: { init: "createPassword" } })}
            />
          )}
        </SettingsItem>

        <SettingsItem title={m.vnc_password_title()} description={m.vnc_password_description()}>
          {!passwordOpen && (
            <div className="flex items-center gap-x-2">
              {state.vncPassword && (
                <Button
                  size="SM"
                  theme="blank"
                  type="button"
                  text={m.vnc_remove_password()}
                  loading={busy === "remove"}
                  disabled={isBusy}
                  onClick={() =>
                    run("remove", "setVNCPassword", { password: "" }, () =>
                      notifications.success(m.vnc_password_removed()),
                    )
                  }
                />
              )}
              <Button
                size="SM"
                theme="light"
                type="button"
                text={state.vncPassword ? m.vnc_change_password() : m.vnc_set_password()}
                data-testid="vnc-set-password"
                disabled={isBusy}
                onClick={() => setPasswordOpen(true)}
              />
            </div>
          )}
        </SettingsItem>

        {passwordOpen && (
          <form
            className="flex items-end gap-x-2"
            onSubmit={e => {
              e.preventDefault();
              void run("save", "setVNCPassword", { password }, () => {
                closePassword();
                notifications.success(m.vnc_password_saved());
              });
            }}
          >
            <InputFieldWithLabel
              id="vnc-password"
              size="SM"
              type="password"
              autoComplete="off"
              autoFocus
              maxLength={passwordMaxLength}
              pattern="[ -~]*"
              label={m.vnc_password_label({ max: passwordMaxLength })}
              value={password}
              onChange={e => setPassword(e.target.value)}
            />
            <Button
              size="SM"
              theme="primary"
              type="submit"
              text={m.vnc_save_password()}
              loading={busy === "save"}
              disabled={isBusy || password === ""}
            />
            <Button
              size="SM"
              theme="blank"
              type="button"
              text={m.cancel()}
              onClick={closePassword}
            />
          </form>
        )}
      </SettingsSection>

      {state.viewers.length > 0 && (
        <SettingsSection
          title={m.vnc_viewers()}
          status={`${state.viewers.length} / ${state.maxViewers}`}
        >
          {state.viewers.map((viewer, index) => (
            <InfoRow key={`${viewer.address}-${index}`} label={viewer.address}>
              {viewerDetail(viewer)}
            </InfoRow>
          ))}
        </SettingsSection>
      )}
    </>
  );
}
