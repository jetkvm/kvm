import { useCallback, useEffect, useEffectEvent, useState } from "react";
import { Navigate, useOutletContext } from "react-router";

import { isOnDevice } from "@/main";
import notifications from "@/notifications";
import { Button } from "@components/Button";
import { CopyField } from "@components/CopyField";
import { InfoRow } from "@components/InfoRow";
import { InputFieldWithLabel } from "@components/InputField";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import { useNetworkStateStore, type VncState, type VncViewer } from "@hooks/stores";
import type { useVncState } from "@hooks/useVncState";
import { m } from "@localizations/messages.js";

const passwordMaxLength = 8;
const valueText = "text-sm leading-5 text-ink-muted md:text-[13px]";

function viewerDetail(viewer: VncViewer) {
  const picture = { h264: "H.264", jpeg: "JPEG", raw: m.vnc_viewer_uncompressed() }[viewer.mode];
  return `${picture} · ${viewer.encrypted ? m.vnc_viewer_encrypted() : m.vnc_viewer_not_encrypted()}`;
}

export default function SettingsAccessVncRoute() {
  const { vnc } = useOutletContext<{ vnc: ReturnType<typeof useVncState> }>();
  const { state, refresh, apply, send } = vnc;
  const deviceAddress = useNetworkStateStore(network => network.ipv4_address);
  const [busy, setBusy] = useState<string | null>(null);
  const [password, setPassword] = useState("");
  // "enable" is the form that the switch opens when no password is set yet.
  const [form, setForm] = useState<"enable" | "change" | null>(null);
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

  // Recheck the sidebar snapshot on entry. Direct links already request it in Settings.
  const refreshOnOpen = useEffectEvent(() => {
    if (state) refresh();
  });
  useEffect(() => refreshOnOpen(), []);

  const closeForm = () => {
    setPassword("");
    setForm(null);
  };

  if (vnc.unavailable) return <Navigate to="../.." replace />;

  if (state === null) {
    return <SettingsPageHeader title={m.vnc_title()} description={m.vnc_description()} />;
  }

  const setEnabled = (enabled: boolean) => run("enable", "setVNCEnabled", { enabled });
  const savePassword = () =>
    run("save", "setVNCPassword", { password }, () => {
      const turnOn = form === "enable";
      closeForm();
      if (turnOn) void setEnabled(true);
      else notifications.success(m.vnc_password_saved());
    });
  const passwordForm = (
    <form
      className="flex items-end gap-x-2"
      onSubmit={e => {
        e.preventDefault();
        void savePassword();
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
        disabled={isBusy}
        onClick={closeForm}
      />
    </form>
  );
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
          !state.error &&
          state.viewers.length > 0 && (
            <span className="rounded-full bg-green-100 px-2 py-0.5 text-xs font-medium text-green-700 dark:bg-green-900/30 dark:text-green-400">
              {m.vnc_status_in_use()}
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
            checked={state.enabled || form === "enable"}
            disabled={isBusy}
            onChange={e => {
              if (form === "enable") closeForm();
              else if (e.target.checked && !state.vncPassword) setForm("enable");
              else {
                closeForm();
                void setEnabled(e.target.checked);
              }
            }}
          />
        </SettingsItem>
        {form === "enable" && passwordForm}
        {state.enabled && address && (
          <SettingsItem title={m.vnc_address()}>
            <CopyField value={address} testId="vnc-address-copy" />
          </SettingsItem>
        )}
        {form === "change" && passwordForm}
        {form !== "change" && state.vncPassword && (
          <SettingsItem title={m.vnc_password_title()}>
            <div className="flex items-center gap-x-3">
              <span aria-hidden className={valueText}>
                {"•".repeat(passwordMaxLength)}
              </span>
              <Button
                size="SM"
                theme="light"
                type="button"
                text={m.vnc_change_password()}
                data-testid="vnc-change-password"
                disabled={isBusy}
                onClick={() => setForm("change")}
              />
            </div>
          </SettingsItem>
        )}
      </SettingsSection>

      {state.error && (
        <p role="alert" className="px-1 text-[13px] leading-5 text-danger-ink">
          {m.vnc_start_failed({ error: state.error })}
        </p>
      )}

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
