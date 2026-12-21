import { ArrowSquareOutIcon } from "@phosphor-icons/react/ArrowSquareOut";
import { KeyIcon } from "@phosphor-icons/react/Key";
import { useCallback, useEffect, useState } from "react";

import notifications from "@/notifications";
import { Button, LinkButton } from "@components/Button";
import { ConfirmDialog, DialogList } from "@components/ConfirmDialog";
import { CopyField } from "@components/CopyField";
import { InfoRow } from "@components/InfoRow";
import { InlineError } from "@components/InlineError";
import { InputFieldWithLabel } from "@components/InputField";
import { LinkCard, LinkCards } from "@components/LinkCard";
import { TailnetArt } from "@components/LinkCardArt";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { StateLine, type Tone } from "@components/StateLine";
import Switch from "@components/Switch";
import { defaultControlURL } from "@components/TailscaleHttps";
import { TailscaleStatus } from "@hooks/stores";
import { useTailscaleStatus } from "@hooks/useTailscaleStatus";
import { m } from "@localizations/messages.js";

const serverDefault = "default";
const serverCustom = "custom";
const tailnetAdminMachines = "https://login.tailscale.com/admin/machines";

function connectionState(status: TailscaleStatus): { tone: Tone; label: string; hint?: string } {
  if (status.running) return { tone: "ok", label: m.tailscale_connected() };
  if (status.builtin && !status.enabled) return { tone: "idle", label: m.tailscale_off() };
  if (status.backendState === "NeedsLogin")
    return { tone: "attention", label: m.tailscale_needs_login() };
  if (status.backendState === "NeedsMachineAuth")
    return { tone: "attention", label: m.tailscale_needs_approval() };
  if (status.error) return { tone: "error", label: m.tailscale_stopped() };
  if (status.builtin) return { tone: "busy", label: m.tailscale_connecting() };
  return { tone: "idle", label: m.tailscale_stopped(), hint: status.backendState };
}

export default function SettingsAccessTailscaleRoute() {
  const { status, refresh, send } = useTailscaleStatus();
  const [server, setServer] = useState(serverDefault);
  const [serverURL, setServerURL] = useState("");
  const [authKey, setAuthKey] = useState("");
  const [authKeyOpen, setAuthKeyOpen] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [serverSync, setServerSync] = useState(0);
  const [confirmSwitch, setConfirmSwitch] = useState(false);
  const isBusy = busy !== null;

  const activeServerURL = status?.controlURL ?? defaultControlURL;
  const customServerActive = activeServerURL !== defaultControlURL;
  useEffect(() => {
    setServer(customServerActive ? serverCustom : serverDefault);
    setServerURL(customServerActive ? activeServerURL : "");
  }, [activeServerURL, customServerActive, serverSync]);

  const run = useCallback(
    async (method: string, params: object, onSuccess?: () => void, onError?: () => void) => {
      setBusy(method);
      setError("");
      const sent = await send(method, params, resp => {
        setBusy(null);
        if ("error" in resp) {
          const { data, message } = resp.error;
          setError(m.tailscale_update_failed({ error: typeof data === "string" ? data : message }));
          onError?.();
        } else {
          onSuccess?.();
        }
        refresh();
      });
      if (!sent) {
        setBusy(null);
        onError?.();
      }
    },
    [refresh, send],
  );

  useEffect(() => setBusy(null), [send]);

  const closeAuthKey = () => {
    setAuthKey("");
    setAuthKeyOpen(false);
  };

  const saveServer = (controlURL: string) =>
    run(
      "setTailscaleControlURL",
      { controlURL },
      () => notifications.success(m.tailscale_control_server_update_success()),
      controlURL === "" ? () => setServerSync(n => n + 1) : undefined,
    );

  if (status === null || !status.installed) {
    return (
      <SettingsPageHeader title={m.tailscale_title()} description={m.tailscale_description()} />
    );
  }

  const builtin = Boolean(status.builtin);
  const needsLogin = status.backendState === "NeedsLogin";
  const needsApproval = status.backendState === "NeedsMachineAuth";
  const ipv4 = status.self?.tailscaleIPs?.find(ip => !ip.includes(":"));
  const ipv6 = status.self?.tailscaleIPs?.find(ip => ip.includes(":"));
  const address = ipv4 ?? ipv6;
  const dnsName = status.self?.dnsName?.replace(/\.$/, "");
  const exitNode = status.running ? status.exitNode : undefined;

  const logOut = {
    text: m.log_out(),
    loading: busy === "logoutTailscale",
    disabled: isBusy,
    onClick: () => void run("logoutTailscale", {}),
  };

  const useAuthKey = builtin && (
    <Button
      size="XS"
      theme="blank"
      type="button"
      text={m.tailscale_use_auth_key()}
      LeadingIcon={KeyIcon}
      onClick={() => setAuthKeyOpen(true)}
    />
  );

  return (
    <>
      <SettingsPageHeader title={m.tailscale_title()} description={m.tailscale_description()} />

      <SettingsSection>
        <SettingsItem
          title={(status.running && status.tailnet) || m.tailscale_title()}
          description={<StateLine testId="tailscale" {...connectionState(status)} />}
        >
          {builtin && (
            <Switch
              aria-label={m.tailscale_enable_title()}
              checked={Boolean(status.enabled)}
              disabled={isBusy}
              onChange={e => run("setTailscaleEnabled", { enabled: e.target.checked })}
            />
          )}
        </SettingsItem>

        {status.error && <InlineError text={m.tailscale_start_failed({ error: status.error })} />}

        {needsApproval && (
          <SettingsItem
            title={m.tailscale_needs_approval_description()}
            action={builtin && <Button size="SM" theme="light" type="button" {...logOut} />}
          />
        )}

        {status.running && address && (
          <SettingsItem
            title={m.tailscale_address_title()}
            description={m.tailscale_address_description()}
            action={
              <div className="w-48 max-w-full">
                <CopyField value={address} testId="tailscale-copy-address" />
              </div>
            }
          />
        )}

        {exitNode && (
          <SettingsItem
            title={m.tailscale_exit_node_title()}
            description={
              exitNode.enabled && exitNode.approved ? (
                <StateLine
                  testId="tailscale-exit-node"
                  tone="ok"
                  label={m.tailscale_exit_node_ready()}
                  hint={m.tailscale_exit_node_ready_hint()}
                />
              ) : (
                m.tailscale_exit_node_description()
              )
            }
          >
            <Switch
              aria-label={m.tailscale_exit_node_title()}
              checked={exitNode.enabled}
              disabled={isBusy}
              onChange={e => run("setTailscaleExitNode", { enabled: e.target.checked })}
            />
          </SettingsItem>
        )}

        {exitNode?.error && (
          <InlineError text={m.tailscale_exit_node_failed({ error: exitNode.error })} />
        )}

        {exitNode?.enabled && !exitNode.approved && (
          <SettingsItem
            status="attention"
            title={m.tailscale_exit_node_needs_approval()}
            description={customServerActive ? m.tailscale_exit_node_approve_on_server() : undefined}
            action={
              !customServerActive && (
                <LinkButton
                  size="SM"
                  theme="light"
                  text={m.tailscale_exit_node_approve()}
                  TrailingIcon={ArrowSquareOutIcon}
                  to={tailnetAdminMachines}
                  target="_blank"
                />
              )
            }
          />
        )}

        {!builtin && (
          <SettingsItem
            title={m.tailscale_switch_builtin_button()}
            description={
              needsLogin ? m.tailscale_external_needs_login() : m.tailscale_external_description()
            }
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
        )}

        {!status.running && (
          <SettingsItem
            title={m.tailscale_control_server_title()}
            description={m.tailscale_control_server_description()}
          >
            <Select
              size="SM"
              value={server}
              disabled={isBusy}
              onChange={next => {
                setServer(next);
                if (next === serverDefault && customServerActive) void saveServer("");
              }}
              options={[
                { value: serverDefault, label: m.tailscale_control_server_default() },
                { value: serverCustom, label: m.tailscale_control_server_custom() },
              ]}
            />
          </SettingsItem>
        )}

        {!status.running && server === serverCustom && (
          <div className="flex items-end gap-x-2">
            <InputFieldWithLabel
              size="SM"
              label={m.tailscale_control_server_custom_url_label()}
              placeholder={m.tailscale_control_server_custom_url_placeholder()}
              value={serverURL}
              onChange={e => setServerURL(e.target.value)}
            />
            <Button
              size="SM"
              theme="primary"
              type="button"
              text={m.tailscale_save()}
              loading={busy === "setTailscaleControlURL"}
              disabled={isBusy || serverURL.trim() === "" || serverURL.trim() === activeServerURL}
              onClick={() => saveServer(serverURL.trim())}
            />
          </div>
        )}
      </SettingsSection>

      {error && (
        <div data-testid="tailscale-error" className="px-1">
          <InlineError text={error} />
        </div>
      )}

      {needsLogin && builtin && !authKeyOpen && (
        <LinkCards>
          <LinkCard
            {...(status.authURL
              ? { href: status.authURL, description: m.tailscale_login_open() }
              : {
                  onClick: () => run("loginTailscale", { authKey: "" }),
                  loading: isBusy,
                  description: m.tailscale_login_description(),
                })}
            title={m.tailscale_login_title()}
            art={<TailnetArt />}
            secondary={useAuthKey}
          />
        </LinkCards>
      )}

      {needsLogin && builtin && authKeyOpen && (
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
              onClick={() => run("loginTailscale", { authKey: authKey.trim() }, closeAuthKey)}
            />
            <Button
              size="SM"
              theme="blank"
              type="button"
              text={m.cancel()}
              onClick={closeAuthKey}
            />
          </div>
        </SettingsSection>
      )}

      {status.running && (
        <SettingsSection title={m.tailscale_information()} action={builtin ? logOut : undefined}>
          {status.self && (
            <div className="space-y-2.5">
              {status.self.hostName && (
                <InfoRow label={m.tailscale_hostname()}>{status.self.hostName}</InfoRow>
              )}
              {dnsName && <InfoRow label={m.tailscale_dns_name()}>{dnsName}</InfoRow>}
              {ipv4 && ipv6 && <InfoRow label={m.tailscale_ipv6()}>{ipv6}</InfoRow>}
              {customServerActive && (
                <InfoRow label={m.tailscale_control_server_title()}>{activeServerURL}</InfoRow>
              )}
            </div>
          )}
        </SettingsSection>
      )}

      <ConfirmDialog
        open={confirmSwitch}
        onClose={() => setConfirmSwitch(false)}
        variant="warning"
        title={m.tailscale_switch_builtin_title()}
        description={m.tailscale_switch_builtin_description()}
        confirmText={m.tailscale_switch_builtin_confirm()}
        onConfirm={() => {
          setConfirmSwitch(false);
          void run("switchTailscaleToBuiltin", {}, () =>
            notifications.success(m.tailscale_switch_builtin_success()),
          );
        }}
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
