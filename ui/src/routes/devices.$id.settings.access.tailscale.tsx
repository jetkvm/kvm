import { LuRefreshCcw } from "react-icons/lu";
import { useCallback, useEffect, useRef, useState } from "react";

import { Button } from "@components/Button";
import { GridCard } from "@components/Card";
import Checkbox from "@components/Checkbox";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { InfoRow } from "@components/InfoRow";
import { InputFieldWithLabel } from "@components/InputField";
import { NestedSettingsGroup } from "@components/NestedSettingsGroup";
import { SelectMenuBasic } from "@components/SelectMenuBasic";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { TailscaleOnlyAccess, TailscaleStatus } from "@hooks/stores";
import { JsonRpcRequest, JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";
import notifications from "@/notifications";

const defaultControlURL = "https://controlplane.tailscale.com";
const controlServerModeDefault = "default";
const controlServerModeCustom = "custom";
type ControlServerMode = typeof controlServerModeDefault | typeof controlServerModeCustom;

function rpcErrorMessage(resp: JsonRpcResponse) {
  if (!("error" in resp)) return null;
  return typeof resp.error.data === "string" ? resp.error.data : resp.error.message;
}

export default function SettingsAccessTailscaleRoute() {
  const [status, setStatus] = useState<TailscaleStatus | null>(null);
  const [controlURLInput, setControlURLInput] = useState("");
  const [controlServerMode, setControlServerMode] =
    useState<ControlServerMode>(controlServerModeDefault);
  const [isSavingControlURL, setIsSavingControlURL] = useState(false);
  const [authKey, setAuthKey] = useState("");
  const [isBusy, setIsBusy] = useState(false);
  const [confirmSwitch, setConfirmSwitch] = useState(false);
  const [onlyAccess, setOnlyAccess] = useState<TailscaleOnlyAccess | null>(null);
  const [confirmOnlyAccess, setConfirmOnlyAccess] = useState(false);

  const statusEvents = useRef(0);
  const onlyAccessEvents = useRef(0);

  const onStatusEvent = useCallback((payload: JsonRpcRequest) => {
    if (payload.method === "tailscaleOnlyAccess") {
      onlyAccessEvents.current++;
      setOnlyAccess(payload.params as TailscaleOnlyAccess);
      return;
    }
    if (payload.method !== "tailscaleStatus") return;
    statusEvents.current++;
    setStatus(payload.params as TailscaleStatus);
  }, []);
  const { send } = useJsonRpc(onStatusEvent);

  const refreshStatus = useCallback(() => {
    const eventsBefore = statusEvents.current;
    void send("getTailscaleStatus", {}, resp => {
      if ("error" in resp || statusEvents.current !== eventsBefore) return;
      setStatus(resp.result as TailscaleStatus);
    });
    const onlyAccessEventsBefore = onlyAccessEvents.current;
    void send("getTailscaleOnlyAccess", {}, resp => {
      if ("error" in resp || onlyAccessEvents.current !== onlyAccessEventsBefore) return;
      setOnlyAccess(resp.result as TailscaleOnlyAccess);
    });
  }, [send]);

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
      setIsBusy(true);
      const sent = await send(method, params, resp => {
        setIsBusy(false);
        const error = rpcErrorMessage(resp);
        if (error) notifications.error(m.tailscale_update_failed({ error }));
        else onSuccess?.();
        refreshStatus();
      });
      if (!sent) setIsBusy(false);
    },
    [refreshStatus, send],
  );

  const switchToBuiltin = useCallback(async () => {
    setConfirmSwitch(false);
    setIsBusy(true);
    const sent = await send("switchTailscaleToBuiltin", {}, resp => {
      setIsBusy(false);
      const error = rpcErrorMessage(resp);
      if (error) notifications.error(m.tailscale_update_failed({ error }));
      else notifications.success(m.tailscale_switch_builtin_success());
      refreshStatus();
    });
    if (!sent) setIsBusy(false);
  }, [refreshStatus, send]);

  useEffect(() => {
    setIsBusy(false);
    setIsSavingControlURL(false);
    refreshStatus();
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
  const onlyAccessOn = !!onlyAccess?.enabled;

  return (
    <div className="space-y-4">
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
                LeadingIcon={LuRefreshCcw}
                onClick={refreshStatus}
              />
            )}
          </div>
        }
      />

      <div className="space-y-3">
        <div className="space-y-4">
          {status.builtin ? (
            <SettingsItem
              title={m.tailscale_enable_title()}
              description={m.tailscale_enable_description()}
            >
              <Checkbox
                aria-label={m.tailscale_enable_title()}
                checked={status.enabled}
                disabled={isBusy || onlyAccessOn}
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
              >
                <Button
                  size="SM"
                  theme="light"
                  type="button"
                  text={m.tailscale_switch_builtin_confirm()}
                  disabled={isBusy}
                  onClick={() => setConfirmSwitch(true)}
                />
              </SettingsItem>
            )
          )}

          {status.builtin && onlyAccess && (onlyAccessOn || status.running) && (
            <SettingsItem
              title={m.tailscale_only_title()}
              description={m.tailscale_only_description()}
            >
              <Checkbox
                aria-label={m.tailscale_only_title()}
                checked={onlyAccessOn}
                disabled={isBusy || (!onlyAccessOn && !onlyAccess.throughTailscale)}
                onChange={e => {
                  if (e.target.checked) setConfirmOnlyAccess(true);
                  else runAction("setTailscaleOnlyAccess", { enabled: false });
                }}
              />
            </SettingsItem>
          )}

          <SettingsItem
            title={m.tailscale_control_server_title()}
            description={m.tailscale_control_server_description()}
          >
            <SelectMenuBasic
              size="SM"
              label=""
              value={controlServerMode}
              disabled={onlyAccessOn}
              onChange={(e: React.ChangeEvent<HTMLSelectElement>) =>
                setControlServerMode(e.target.value as ControlServerMode)
              }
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
            <NestedSettingsGroup>
              {controlServerMode === controlServerModeCustom && (
                <InputFieldWithLabel
                  size="SM"
                  label={m.tailscale_control_server_custom_url_label()}
                  placeholder={m.tailscale_control_server_custom_url_placeholder()}
                  value={controlURLInput}
                  disabled={onlyAccessOn}
                  onChange={e => setControlURLInput(e.target.value)}
                />
              )}
              <div className="flex items-center gap-x-2">
                <Button
                  size="SM"
                  theme="primary"
                  type="button"
                  text={isSavingControlURL ? m.tailscale_saving() : m.tailscale_save()}
                  disabled={
                    isSavingControlURL ||
                    onlyAccessOn ||
                    (controlServerMode === controlServerModeCustom && controlURLInput.trim() === "")
                  }
                  onClick={saveControlURL}
                />
              </div>
            </NestedSettingsGroup>
          )}
        </div>

        {status.error && (
          <p className="pt-2 text-sm text-red-600 dark:text-red-400">
            {m.tailscale_start_failed({ error: status.error })}
          </p>
        )}

        {status.running && status.self && (
          <GridCard>
            <div className="animate-fadeIn p-4 text-black opacity-0 animation-duration-500 dark:text-white">
              <div className="space-y-3">
                <h3 className="text-base font-bold text-slate-900 dark:text-white">
                  {m.tailscale_information()}
                </h3>
                <div className="space-y-2">
                  {status.self.hostName && (
                    <InfoRow label={m.tailscale_hostname()}>{status.self.hostName}</InfoRow>
                  )}
                  {status.tailnet && (
                    <InfoRow label={m.tailscale_tailnet()}>{status.tailnet}</InfoRow>
                  )}
                  {ipv4 && <InfoRow label={m.tailscale_ipv4()}>{ipv4}</InfoRow>}
                  {ipv6 && <InfoRow label={m.tailscale_ipv6()}>{ipv6}</InfoRow>}
                  {status.self.dnsName && (
                    <InfoRow label={m.tailscale_dns_name()}>
                      {status.self.dnsName.replace(/\.$/, "")}
                    </InfoRow>
                  )}
                </div>
              </div>
            </div>
          </GridCard>
        )}

        {needsLogin && (
          <div className="space-y-2 pt-2">
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {status.builtin || status.authURL
                ? m.tailscale_auth_description()
                : m.tailscale_external_needs_login()}
            </p>
            {status.authURL && (
              <a
                href={status.authURL}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-block text-sm font-medium break-all text-blue-500 hover:text-blue-600 dark:text-blue-400 dark:hover:text-blue-300"
              >
                {status.authURL}
              </a>
            )}
            {status.builtin && !status.authURL && (
              <Button
                size="SM"
                theme="light"
                type="button"
                text={m.tailscale_get_login_link()}
                disabled={isBusy || onlyAccessOn}
                onClick={() => runAction("loginTailscale", { authKey: "" })}
              />
            )}
            {status.builtin && (
              <div className="flex items-end gap-x-2">
                <InputFieldWithLabel
                  id="tailscale-auth-key"
                  size="SM"
                  type="password"
                  autoComplete="off"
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
                  disabled={isBusy || onlyAccessOn || authKey.trim() === ""}
                  onClick={() =>
                    runAction("loginTailscale", { authKey: authKey.trim() }, () => setAuthKey(""))
                  }
                />
              </div>
            )}
          </div>
        )}

        {needsApproval && (
          <p className="pt-2 text-sm text-slate-600 dark:text-slate-400">
            {m.tailscale_needs_approval_description()}
          </p>
        )}

        {!status.builtin && !status.running && !needsLogin && (
          <p className="pt-2 text-sm text-slate-600 dark:text-slate-400">
            {m.tailscale_installed_not_running()}
            {status.backendState &&
              m.tailscale_installed_not_running_state({
                state: status.backendState,
              })}
          </p>
        )}

        {status.builtin && (status.running || needsApproval) && (
          <div className="pt-2">
            <Button
              size="SM"
              theme="light"
              type="button"
              text={m.log_out()}
              disabled={isBusy || onlyAccessOn}
              onClick={() => runAction("logoutTailscale", {})}
            />
          </div>
        )}
      </div>

      <ConfirmDialog
        open={confirmOnlyAccess}
        onClose={() => setConfirmOnlyAccess(false)}
        variant="danger"
        title={m.tailscale_only_dialog_title()}
        description={m.tailscale_only_dialog_description()}
        confirmText={m.tailscale_only_dialog_confirm()}
        isConfirming={isBusy}
        onConfirm={() =>
          runAction("setTailscaleOnlyAccess", { enabled: true }, () => setConfirmOnlyAccess(false))
        }
      />

      <ConfirmDialog
        open={confirmSwitch}
        onClose={() => setConfirmSwitch(false)}
        variant="warning"
        title={m.tailscale_switch_builtin_title()}
        description={m.tailscale_switch_builtin_description()}
        confirmText={m.tailscale_switch_builtin_confirm()}
        onConfirm={switchToBuiltin}
      >
        <div className="text-sm">
          <p className="font-medium text-slate-950 dark:text-white">
            {m.tailscale_switch_builtin_not_kept()}
          </p>
          <ul className="mt-1 list-disc space-y-0.5 pl-4 text-slate-700 dark:text-slate-300">
            <li>{m.tailscale_switch_builtin_not_kept_ssh()}</li>
            <li>{m.tailscale_switch_builtin_not_kept_routes()}</li>
            <li>{m.tailscale_switch_builtin_not_kept_hostname()}</li>
          </ul>
        </div>
      </ConfirmDialog>
    </div>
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
    <span className="rounded-full bg-slate-100 px-2 py-0.5 text-xs font-medium text-slate-600 dark:bg-slate-700 dark:text-slate-400">
      {status.builtin && !status.error ? m.tailscale_connecting() : m.tailscale_stopped()}
    </span>
  );
}
