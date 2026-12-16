import { KeyIcon } from "@phosphor-icons/react/Key";
import { useCallback, useEffect, useState } from "react";

import notifications from "@/notifications";
import { formatters } from "@/utils";
import { Button } from "@components/Button";
import { InfoRow } from "@components/InfoRow";
import { InputFieldWithLabel } from "@components/InputField";
import { LinkCard, LinkCards } from "@components/LinkCard";
import { NetbirdArt } from "@components/LinkCardArt";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import type { NetbirdStatus } from "@hooks/stores";
import { useNetbirdStatus } from "@hooks/useNetbirdStatus";
import { m } from "@localizations/messages.js";

const defaultServerURL = "https://api.netbird.io";
const serverDefault = "default";
const serverCustom = "custom";

export default function SettingsAccessNetbirdRoute() {
  const { status, refresh, send } = useNetbirdStatus();
  const [server, setServer] = useState(serverDefault);
  const [serverURL, setServerURL] = useState("");
  const [setupKey, setSetupKey] = useState("");
  const [setupKeyOpen, setSetupKeyOpen] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const isBusy = busy !== null;

  const activeServerURL = status?.managementURL ?? defaultServerURL;
  const customServerActive = activeServerURL !== defaultServerURL;
  useEffect(() => {
    setServer(customServerActive ? serverCustom : serverDefault);
    setServerURL(customServerActive ? activeServerURL : "");
  }, [activeServerURL, customServerActive]);

  const run = useCallback(
    async (method: string, params: object, onSuccess?: () => void) => {
      setBusy(method);
      const sent = await send(method, params, resp => {
        setBusy(null);
        if ("error" in resp) {
          const { data, message } = resp.error;
          notifications.error(
            m.netbird_update_failed({ error: typeof data === "string" ? data : message }),
          );
        } else {
          onSuccess?.();
        }
        refresh();
      });
      if (!sent) setBusy(null);
    },
    [refresh, send],
  );

  useEffect(() => setBusy(null), [refresh]);

  const closeSetupKey = () => {
    setSetupKey("");
    setSetupKeyOpen(false);
  };

  if (status === null) {
    return <SettingsPageHeader title={m.netbird_title()} description={m.netbird_description()} />;
  }

  const requestingLogin = busy === "loginNetbird" && status.state === "connecting";
  const needsLogin = status.state === "needs-login" || requestingLogin;
  const connecting = status.state === "connecting" && !requestingLogin && !status.error;

  return (
    <>
      <SettingsPageHeader
        title={m.netbird_title()}
        description={m.netbird_description()}
        action={status.enabled && !status.loginURL && statusBadge(status.state)}
      />

      <SettingsSection>
        <SettingsItem title={m.netbird_enable_title()} description={m.netbird_enable_description()}>
          <Switch
            aria-label={m.netbird_enable_title()}
            checked={status.enabled}
            disabled={isBusy}
            onChange={e => run("setNetbirdEnabled", { enabled: e.target.checked })}
          />
        </SettingsItem>

        <SettingsItem title={m.netbird_server_title()} description={m.netbird_server_description()}>
          <Select
            size="SM"
            value={server}
            onChange={setServer}
            options={[
              { value: serverDefault, label: m.netbird_server_default() },
              { value: serverCustom, label: m.netbird_server_custom() },
            ]}
          />
        </SettingsItem>

        {(server === serverCustom || customServerActive) && (
          <div className="flex items-end gap-x-2">
            {server === serverCustom && (
              <InputFieldWithLabel
                size="SM"
                label={m.netbird_server_url_label()}
                placeholder="https://netbird.example.com"
                value={serverURL}
                onChange={e => setServerURL(e.target.value)}
              />
            )}
            <Button
              size="SM"
              theme="primary"
              type="button"
              text={m.netbird_save()}
              loading={busy === "setNetbirdManagementURL"}
              disabled={isBusy || (server === serverCustom && serverURL.trim() === "")}
              onClick={() =>
                run(
                  "setNetbirdManagementURL",
                  { managementURL: server === serverCustom ? serverURL.trim() : "" },
                  () => notifications.success(m.netbird_server_updated()),
                )
              }
            />
          </div>
        )}
      </SettingsSection>

      {status.error && (
        <p role="alert" className="px-1 text-[13px] leading-5 text-danger-ink">
          {m.netbird_connect_failed({ error: status.error })}
        </p>
      )}

      {connecting && (
        <div role="status">
          <LinkCard state="waiting" title={m.netbird_connecting_title()} />
        </div>
      )}

      {needsLogin && !setupKeyOpen && (
        <LinkCards>
          <LinkCard
            {...(status.loginURL
              ? {
                  href: status.loginURL,
                  title: m.netbird_waiting_confirmation(),
                  description: (
                    <>
                      {status.loginCode && (
                        <>
                          <span className="my-1 block font-mono text-lg font-semibold tracking-wider text-ink">
                            {status.loginCode}
                          </span>
                          {m.netbird_login_verify_code()}
                        </>
                      )}
                      <span className="mt-1 block font-medium text-accent-ink">
                        {m.netbird_login_open()}
                      </span>
                    </>
                  ),
                }
              : {
                  title: m.netbird_login_title(),
                  art: <NetbirdArt />,
                  onClick: () => run("loginNetbird", { setupKey: "" }),
                  loading: isBusy,
                  description: m.netbird_login_description(),
                })}
            secondary={
              <Button
                size="XS"
                theme="blank"
                type="button"
                text={m.netbird_use_setup_key()}
                LeadingIcon={KeyIcon}
                onClick={() => setSetupKeyOpen(true)}
              />
            }
          />
        </LinkCards>
      )}

      {needsLogin && setupKeyOpen && (
        <SettingsSection>
          <div className="flex items-end gap-x-2">
            <InputFieldWithLabel
              id="netbird-setup-key"
              size="SM"
              type="password"
              autoComplete="off"
              autoFocus
              label={m.netbird_setup_key_label()}
              value={setupKey}
              onChange={e => setSetupKey(e.target.value)}
            />
            <Button
              size="SM"
              theme="primary"
              type="button"
              text={m.netbird_connect()}
              loading={busy === "loginNetbird"}
              disabled={isBusy || setupKey.trim() === ""}
              onClick={() => run("loginNetbird", { setupKey: setupKey.trim() }, closeSetupKey)}
            />
            <Button
              size="SM"
              theme="blank"
              type="button"
              text={m.cancel()}
              onClick={closeSetupKey}
            />
          </div>
        </SettingsSection>
      )}

      {status.ipv4 && (
        <SettingsSection
          title={m.netbird_information()}
          action={{
            text: m.log_out(),
            loading: busy === "logoutNetbird",
            disabled: isBusy,
            onClick: () => void run("logoutNetbird", {}),
          }}
        >
          {status.dnsName && <InfoRow label={m.netbird_dns_name()}>{status.dnsName}</InfoRow>}
          <InfoRow label={m.netbird_ipv4()}>{status.ipv4}</InfoRow>
          {status.ipv6 && <InfoRow label={m.netbird_ipv6()}>{status.ipv6}</InfoRow>}
          {status.loginEndsAt && (
            <InfoRow label={m.netbird_login_ends()}>
              {formatters.date(new Date(status.loginEndsAt), {
                hour: "numeric",
                minute: "2-digit",
              })}
            </InfoRow>
          )}
        </SettingsSection>
      )}
    </>
  );
}

function statusBadge(state: NetbirdStatus["state"]) {
  if (state === "connected") {
    return (
      <span className="rounded-full bg-green-100 px-2 py-0.5 text-xs font-medium text-green-700 dark:bg-green-900/30 dark:text-green-400">
        {m.netbird_connected()}
      </span>
    );
  }
  if (state === "needs-login") {
    return (
      <span className="rounded-full bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-700 dark:bg-amber-900/30 dark:text-amber-400">
        {m.netbird_needs_login()}
      </span>
    );
  }
  return null;
}
