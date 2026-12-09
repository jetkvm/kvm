import { ArrowsCounterClockwiseIcon } from "@phosphor-icons/react/ArrowsCounterClockwise";
import { KeyIcon } from "@phosphor-icons/react/Key";
import { useCallback, useEffect, useState } from "react";

import { Button } from "@components/Button";
import { ConfirmDialog, DialogList } from "@components/ConfirmDialog";
import { InfoRow } from "@components/InfoRow";
import { InputFieldWithLabel } from "@components/InputField";
import { LinkCard, LinkCards } from "@components/LinkCard";
import { TailnetArt } from "@components/LinkCardArt";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import { defaultControlURL } from "@components/TailscaleHttps";
import { TailscaleStatus } from "@hooks/stores";
import { useTailscaleStatus } from "@hooks/useTailscaleStatus";
import { JsonRpcResponse } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";
import notifications from "@/notifications";

const controlServerModeDefault = "default";
const controlServerModeCustom = "custom";
type ControlServerMode = typeof controlServerModeDefault | typeof controlServerModeCustom;

function rpcErrorMessage(resp: JsonRpcResponse) {
  if (!("error" in resp)) return null;
  return typeof resp.error.data === "string" ? resp.error.data : resp.error.message;
}

export default function SettingsAccessTailscaleRoute() {
  const [controlURLInput, setControlURLInput] = useState("");
  const [controlServerMode, setControlServerMode] =
    useState<ControlServerMode>(controlServerModeDefault);
  const [isSavingControlURL, setIsSavingControlURL] = useState(false);
  const [authKey, setAuthKey] = useState("");
  const [authKeyOpen, setAuthKeyOpen] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const isBusy = busy !== null;
  const [confirmSwitch, setConfirmSwitch] = useState(false);

  const { status, refresh: refreshStatus, send } = useTailscaleStatus();

  const activeControlURL = status?.controlURL ?? defaultControlURL;
  useEffect(() => {
    if (activeControlURL === defaultControlURL) {
      setControlServerMode(controlServerModeDefault);
      setControlURLInput("");
    } else {
      setControlServerMode(controlServerModeCustom);
      setControlURLInput(activeControlURL);
    }
  }, [activeControlURL]);

  const saveControlURL = useCallback(async () => {
    setIsSavingControlURL(true);
    const nextControlURL =
      controlServerMode === controlServerModeDefault ? "" : controlURLInput.trim();

    const sent = await send("setTailscaleControlURL", { controlURL: nextControlURL }, resp => {
      setIsSavingControlURL(false);
      const error = rpcErrorMessage(resp);
      if (error) {
        notifications.error(m.tailscale_control_server_update_failed({ error }));
        return;
      }

      notifications.success(m.tailscale_control_server_update_success());
      refreshStatus();
    });
    if (!sent) setIsSavingControlURL(false);
  }, [controlServerMode, controlURLInput, refreshStatus, send]);

  const runAction = useCallback(
    async (method: string, params: object, onSuccess?: () => void) => {
      setBusy(method);
      const sent = await send(method, params, resp => {
        setBusy(null);
        const error = rpcErrorMessage(resp);
        if (error) notifications.error(m.tailscale_update_failed({ error }));
        else onSuccess?.();
        refreshStatus();
      });
      if (!sent) setBusy(null);
    },
    [refreshStatus, send],
  );

  const switchToBuiltin = useCallback(async () => {
    setConfirmSwitch(false);
    setBusy("switchTailscaleToBuiltin");
    const sent = await send("switchTailscaleToBuiltin", {}, resp => {
      setBusy(null);
      const error = rpcErrorMessage(resp);
      if (error) notifications.error(m.tailscale_update_failed({ error }));
      else notifications.success(m.tailscale_switch_builtin_success());
      refreshStatus();
    });
    if (!sent) setBusy(null);
  }, [refreshStatus, send]);

  useEffect(() => {
    setBusy(null);
    setIsSavingControlURL(false);
  }, [refreshStatus]);

  if (status === null || !status.installed) {
    return (
      <SettingsPageHeader title={m.tailscale_title()} description={m.tailscale_description()} />
    );
  }

  const ipv4 = status.self?.tailscaleIPs?.find(ip => !ip.includes(":"));
  const ipv6 = status.self?.tailscaleIPs?.find(ip => ip.includes(":"));
  const needsLogin = status.backendState === "NeedsLogin";
  const needsApproval = status.backendState === "NeedsMachineAuth";
  const active = !status.builtin || status.enabled;

  const useAuthKey = status.builtin && (
    <Button
      size="XS"
      theme="blank"
      type="button"
      text={m.tailscale_use_auth_key()}
      LeadingIcon={KeyIcon}
      onClick={() => setAuthKeyOpen(true)}
    />
  );

  const logOut = status.builtin
    ? {
        text: m.log_out(),
        loading: busy === "logoutTailscale",
        disabled: isBusy,
        onClick: () => void runAction("logoutTailscale", {}),
      }
    : undefined;
  const logOutButton = logOut && <Button size="SM" theme="light" type="button" {...logOut} />;

  return (
    <>
      <SettingsPageHeader
        title={m.tailscale_title()}
        description={m.tailscale_description()}
        action={
          <div className="flex items-center gap-x-2">
            {active && <StatusBadge status={status} />}
            {!status.builtin && (
              <Button
                size="XS"
                theme="light"
                type="button"
                text={m.tailscale_refresh()}
                LeadingIcon={ArrowsCounterClockwiseIcon}
                onClick={refreshStatus}
              />
            )}
          </div>
        }
      />

      <SettingsSection>
        {status.builtin ? (
          <SettingsItem
            title={m.tailscale_enable_title()}
            description={m.tailscale_enable_description()}
          >
            <Switch
              aria-label={m.tailscale_enable_title()}
              checked={status.enabled}
              disabled={isBusy}
              onChange={e =>
                runAction("setTailscaleEnabled", {
                  enabled: e.target.checked,
                })
              }
            />
          </SettingsItem>
        ) : (
          status.builtin === false && (
            <SettingsItem
              title={m.tailscale_switch_builtin_button()}
              description={m.tailscale_external_description()}
              action={
                <Button
                  size="SM"
                  theme="light"
                  type="button"
                  text={m.tailscale_switch_builtin_confirm()}
                  loading={busy === "switchTailscaleToBuiltin"}
                  disabled={isBusy}
                  onClick={() => setConfirmSwitch(true)}
                />
              }
            />
          )
        )}

        <SettingsItem
          title={m.tailscale_control_server_title()}
          description={m.tailscale_control_server_description()}
        >
          <Select
            size="SM"
            value={controlServerMode}
            onChange={next => setControlServerMode(next as ControlServerMode)}
            options={[
              {
                value: controlServerModeDefault,
                label: m.tailscale_control_server_default(),
              },
              {
                value: controlServerModeCustom,
                label: m.tailscale_control_server_custom(),
              },
            ]}
          />
        </SettingsItem>

        {(controlServerMode === controlServerModeCustom ||
          activeControlURL !== defaultControlURL) && (
          <div className="flex items-end gap-x-2">
            {controlServerMode === controlServerModeCustom && (
              <InputFieldWithLabel
                size="SM"
                label={m.tailscale_control_server_custom_url_label()}
                placeholder={m.tailscale_control_server_custom_url_placeholder()}
                value={controlURLInput}
                onChange={e => setControlURLInput(e.target.value)}
              />
            )}
            <Button
              size="SM"
              theme="primary"
              type="button"
              text={m.tailscale_save()}
              loading={isSavingControlURL}
              disabled={
                controlServerMode === controlServerModeCustom && controlURLInput.trim() === ""
              }
              onClick={saveControlURL}
            />
          </div>
        )}
      </SettingsSection>

      {status.error && (
        <p role="alert" className="px-1 text-[13px] leading-5 text-danger-ink">
          {m.tailscale_start_failed({ error: status.error })}
        </p>
      )}

      {needsLogin && !authKeyOpen && status.authURL && (
        <LinkCards>
          <LinkCard
            href={status.authURL}
            title={m.tailscale_login_title()}
            description={m.tailscale_login_open()}
            art={<TailnetArt />}
            secondary={useAuthKey}
          />
        </LinkCards>
      )}

      {needsLogin && !authKeyOpen && !status.authURL && status.builtin && (
        <LinkCards>
          <LinkCard
            onClick={() => runAction("loginTailscale", { authKey: "" })}
            loading={isBusy}
            title={m.tailscale_login_title()}
            description={m.tailscale_login_description()}
            art={<TailnetArt />}
            secondary={useAuthKey}
          />
        </LinkCards>
      )}

      {needsLogin && !status.authURL && !status.builtin && (
        <SettingsSection>
          <SettingsItem
            title={m.tailscale_needs_login()}
            description={m.tailscale_external_needs_login()}
          />
        </SettingsSection>
      )}

      {needsLogin && authKeyOpen && status.builtin && (
        <SettingsSection>
          <div className="flex items-end gap-x-2">
            <InputFieldWithLabel
              id="tailscale-auth-key"
              size="SM"
              type="password"
              autoComplete="off"
              autoFocus
              label={m.tailscale_auth_key_label()}
              placeholder="tskey-auth-..."
              value={authKey}
              onChange={e => setAuthKey(e.target.value)}
            />
            <Button
              size="SM"
              theme="primary"
              type="button"
              text={m.tailscale_connect()}
              loading={busy === "loginTailscale"}
              disabled={isBusy || authKey.trim() === ""}
              onClick={() =>
                runAction("loginTailscale", { authKey: authKey.trim() }, () => {
                  setAuthKey("");
                  setAuthKeyOpen(false);
                })
              }
            />
            <Button
              size="SM"
              theme="blank"
              type="button"
              text={m.cancel()}
              onClick={() => {
                setAuthKeyOpen(false);
                setAuthKey("");
              }}
            />
          </div>
        </SettingsSection>
      )}

      {needsApproval && (
        <SettingsSection>
          <SettingsItem
            title={m.tailscale_needs_approval()}
            description={m.tailscale_needs_approval_description()}
            action={logOutButton}
          />
        </SettingsSection>
      )}

      {!status.builtin && !status.running && !needsLogin && (
        <SettingsSection>
          <p className="text-[13px] leading-5 text-ink-muted">
            {m.tailscale_installed_not_running()}
            {status.backendState &&
              m.tailscale_installed_not_running_state({
                state: status.backendState,
              })}
          </p>
        </SettingsSection>
      )}

      {status.running && status.self && (
        <SettingsSection title={m.tailscale_information()} action={logOut}>
          {status.self.hostName && (
            <InfoRow label={m.tailscale_hostname()}>{status.self.hostName}</InfoRow>
          )}
          {status.tailnet && <InfoRow label={m.tailscale_tailnet()}>{status.tailnet}</InfoRow>}
          {ipv4 && <InfoRow label={m.tailscale_ipv4()}>{ipv4}</InfoRow>}
          {ipv6 && <InfoRow label={m.tailscale_ipv6()}>{ipv6}</InfoRow>}
          {status.self.dnsName && (
            <InfoRow label={m.tailscale_dns_name()}>
              {status.self.dnsName.replace(/\.$/, "")}
            </InfoRow>
          )}
        </SettingsSection>
      )}

      {status.running && !status.self && logOutButton && <div>{logOutButton}</div>}

      <ConfirmDialog
        open={confirmSwitch}
        onClose={() => setConfirmSwitch(false)}
        variant="warning"
        title={m.tailscale_switch_builtin_title()}
        description={m.tailscale_switch_builtin_description()}
        confirmText={m.tailscale_switch_builtin_confirm()}
        onConfirm={switchToBuiltin}
      >
        <DialogList
          title={m.tailscale_switch_builtin_not_kept()}
          items={[
            m.tailscale_switch_builtin_not_kept_ssh(),
            m.tailscale_switch_builtin_not_kept_routes(),
            m.tailscale_switch_builtin_not_kept_hostname(),
          ]}
        />
      </ConfirmDialog>
    </>
  );
}

function StatusBadge({ status }: { status: TailscaleStatus }) {
  if (status.running) {
    return (
      <span className="rounded-full bg-green-100 px-2 py-0.5 text-xs font-medium text-green-700 dark:bg-green-900/30 dark:text-green-400">
        {m.tailscale_connected()}
      </span>
    );
  }
  if (status.backendState === "NeedsLogin" || status.backendState === "NeedsMachineAuth") {
    return (
      <span className="rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-700 dark:bg-amber-900/30 dark:text-amber-400">
        {status.backendState === "NeedsLogin"
          ? m.tailscale_needs_login()
          : m.tailscale_needs_approval()}
      </span>
    );
  }
  return (
    <span className="rounded-full bg-surface-strong px-2 py-0.5 text-xs font-medium text-ink-muted">
      {status.builtin && !status.error ? m.tailscale_connecting() : m.tailscale_stopped()}
    </span>
  );
}
