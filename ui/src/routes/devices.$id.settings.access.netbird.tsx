import { KeyIcon } from "@phosphor-icons/react/Key";
import { useCallback, useEffect, useState } from "react";

import notifications from "@/notifications";
import { formatters } from "@/utils";
import { Button } from "@components/Button";
import { CopyField } from "@components/CopyField";
import { InfoRow } from "@components/InfoRow";
import { InlineError } from "@components/InlineError";
import { InputFieldWithLabel } from "@components/InputField";
import { LinkCard, LinkCards } from "@components/LinkCard";
import { NetbirdArt } from "@components/LinkCardArt";
import { NetbirdLoginInstructions } from "@components/NetbirdLoginInstructions";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { StateLine, type Tone } from "@components/StateLine";
import Switch from "@components/Switch";
import type { NetbirdStatus } from "@hooks/stores";
import { defaultNetbirdServerURL, useNetbirdStatus } from "@hooks/useNetbirdStatus";
import { m } from "@localizations/messages.js";

const serverDefault = "default";
const serverCustom = "custom";

function connectionState(status: NetbirdStatus): { tone: Tone; label: string } {
  if (!status.enabled) return { tone: "idle", label: m.netbird_off() };
  if (status.state === "needs-login") return { tone: "attention", label: m.netbird_needs_login() };
  if (status.state === "connected") return { tone: "ok", label: m.netbird_connected() };
  return { tone: status.error ? "error" : "busy", label: m.netbird_connecting() };
}

export default function SettingsAccessNetbirdRoute() {
  const { status, refresh, send } = useNetbirdStatus();
  const [server, setServer] = useState(serverDefault);
  const [serverURL, setServerURL] = useState("");
  const [setupKey, setSetupKey] = useState("");
  const [setupKeyOpen, setSetupKeyOpen] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [serverSync, setServerSync] = useState(0);
  const isBusy = busy !== null;

  const activeServerURL = status?.managementURL ?? defaultNetbirdServerURL;
  const customServerActive = activeServerURL !== defaultNetbirdServerURL;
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
          setError(m.netbird_update_failed({ error: typeof data === "string" ? data : message }));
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

  useEffect(() => setBusy(null), [refresh]);

  const closeSetupKey = () => {
    setSetupKey("");
    setSetupKeyOpen(false);
  };

  const saveServer = (managementURL: string) =>
    run(
      "setNetbirdManagementURL",
      { managementURL },
      () => notifications.success(m.netbird_server_updated()),
      managementURL === "" ? () => setServerSync(n => n + 1) : undefined,
    );

  if (status === null) {
    return <SettingsPageHeader title={m.netbird_title()} description={m.netbird_description()} />;
  }

  const requestingLogin = busy === "loginNetbird" && status.state === "connecting";
  const needsLogin = status.state === "needs-login" || requestingLogin;
  const address = status.ipv4 ?? status.ipv6;
  const connected = status.state === "connected";
  const enrolled = status.enabled && status.hasStoredState === true && !needsLogin;
  const identityKnown = Boolean(status.dnsName || address || status.loginEndsAt);

  return (
    <>
      <SettingsPageHeader title={m.netbird_title()} description={m.netbird_description()} />

      <SettingsSection>
        <SettingsItem
          title={m.netbird_title()}
          description={
            <span role="status">
              <StateLine testId="netbird" {...connectionState(status)} />
            </span>
          }
        >
          <Switch
            aria-label={m.netbird_enable_title()}
            checked={status.enabled}
            disabled={isBusy}
            onChange={e => run("setNetbirdEnabled", { enabled: e.target.checked })}
          />
        </SettingsItem>

        {status.error && <InlineError text={m.netbird_connect_failed({ error: status.error })} />}

        {address && (
          <SettingsItem
            title={m.netbird_address_title()}
            description={m.netbird_address_description()}
            action={
              <div className="w-48 max-w-full">
                <CopyField value={address} testId="netbird-copy-address" />
              </div>
            }
          />
        )}

        {!connected && (
          <SettingsItem
            title={m.netbird_server_title()}
            description={m.netbird_server_description()}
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
                { value: serverDefault, label: m.netbird_server_default() },
                { value: serverCustom, label: m.netbird_server_custom() },
              ]}
            />
          </SettingsItem>
        )}

        {!connected && server === serverCustom && (
          <div className="flex items-end gap-x-2">
            <InputFieldWithLabel
              size="SM"
              label={m.netbird_server_url_label()}
              placeholder="https://netbird.example.com"
              value={serverURL}
              onChange={e => setServerURL(e.target.value)}
            />
            <Button
              size="SM"
              theme="primary"
              type="button"
              text={m.netbird_save()}
              loading={busy === "setNetbirdManagementURL"}
              disabled={isBusy || serverURL.trim() === "" || serverURL.trim() === activeServerURL}
              onClick={() => saveServer(serverURL.trim())}
            />
          </div>
        )}
      </SettingsSection>

      {error && (
        <div data-testid="netbird-error" className="px-1">
          <InlineError text={error} />
        </div>
      )}

      {needsLogin && !setupKeyOpen && (
        <LinkCards>
          <LinkCard
            {...(status.loginURL
              ? {
                  href: status.loginURL,
                  title: m.netbird_waiting_confirmation(),
                  description: <NetbirdLoginInstructions code={status.loginCode} />,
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

      {enrolled && (
        <SettingsSection
          title={m.netbird_information()}
          action={{
            text: m.log_out(),
            loading: busy === "logoutNetbird",
            disabled: isBusy,
            onClick: () => void run("logoutNetbird", {}),
          }}
        >
          <div className="space-y-2.5">
            {status.dnsName && <InfoRow label={m.netbird_dns_name()}>{status.dnsName}</InfoRow>}
            {status.ipv4 && status.ipv6 && (
              <InfoRow label={m.netbird_ipv6()}>{status.ipv6}</InfoRow>
            )}
            {status.loginEndsAt && (
              <InfoRow label={m.netbird_login_ends()}>
                {formatters.date(new Date(status.loginEndsAt), {
                  hour: "numeric",
                  minute: "2-digit",
                })}
              </InfoRow>
            )}
            {((connected && customServerActive) || !identityKnown) && (
              <InfoRow label={m.netbird_server_title()}>{activeServerURL}</InfoRow>
            )}
          </div>
        </SettingsSection>
      )}
    </>
  );
}
