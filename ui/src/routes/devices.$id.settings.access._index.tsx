import { useCallback, useEffect, useState } from "react";
import { useCapability } from "@hooks/stores";
import { Navigate, useLoaderData, type LoaderFunction } from "react-router";

import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { Button } from "@components/Button";
import { SelectMenuBasic } from "@components/SelectMenuBasic";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { NestedSettingsGroup } from "@components/NestedSettingsGroup";
import { TextAreaWithLabel } from "@components/TextArea";
import api from "@/api";
import notifications from "@/notifications";
import { DEVICE_API } from "@/ui.config";
import { isOnDevice } from "@/main";
import { m } from "@localizations/messages.js";

import { LocalDevice } from "./devices.$id";

export interface TLSState {
  mode: "self-signed" | "custom" | "disabled";
  certificate?: string;
  privateKey?: string;
}

const loader: LoaderFunction = async () => {
  if (isOnDevice) {
    const status = await api
      .GET(`${DEVICE_API}/device`)
      .then(res => res.json() as Promise<LocalDevice>);
    return status;
  }
  return null;
};

const sessionTimeoutChoices = ["0", "5", "15", "30", "60"];

function sessionTimeoutLabel(minutes: string) {
  if (minutes === "0") return m.access_session_timeout_off();
  if (minutes === "60") return m.access_session_timeout_1_hour();
  return m.access_session_timeout_minutes({ minutes });
}

function sessionTimeoutOptions(current: string) {
  const choices = sessionTimeoutChoices.includes(current)
    ? sessionTimeoutChoices
    : [...sessionTimeoutChoices, current].sort((a, b) => Number(a) - Number(b));
  return choices.map(value => ({ value, label: sessionTimeoutLabel(value) }));
}

export default function SettingsAccessIndexRoute() {
  const loaderData = useLoaderData() as LocalDevice | null;

  const { navigateTo } = useDeviceUiNavigation();

  const { send } = useJsonRpc();

  const [tlsMode, setTlsMode] = useState<string>("unknown");
  const tls = useCapability("tls");
  const [tlsCert, setTlsCert] = useState<string>("");
  const [tlsKey, setTlsKey] = useState<string>("");
  const [sessionTimeout, setSessionTimeout] = useState<string>("0");

  useEffect(() => {
    send("getLocalAuthSessionTimeout", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setSessionTimeout(String(resp.result as number));
    });
  }, [send]);

  const handleSessionTimeoutChange = (value: string) => {
    send(
      "setLocalAuthSessionTimeout",
      { timeoutMinutes: parseInt(value, 10) },
      (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          notifications.error(
            m.access_session_timeout_update_failed({
              error: String(resp.error.data || ""),
            }),
          );
          return;
        }
        setSessionTimeout(value);
        notifications.success(m.access_session_timeout_updated());
      },
    );
  };

  const getTLSState = useCallback(() => {
    send("getTLSState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return console.error(resp.error);
      const tlsState = resp.result as TLSState;

      setTlsMode(tlsState.mode);
      if (tlsState.certificate) setTlsCert(tlsState.certificate);
      if (tlsState.privateKey) setTlsKey(tlsState.privateKey);
    });
  }, [send]);

  const updateTlsState = useCallback(
    (mode: string, cert?: string, key?: string) => {
      const state = { mode } as TLSState;
      if (cert && key) {
        state.certificate = cert;
        state.privateKey = key;
      }

      send("setTLSState", { state }, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          notifications.error(
            m.access_failed_update_tls({
              error: resp.error.data || m.unknown_error(),
            }),
          );
          return;
        }

        notifications.success(m.access_tls_updated());
      });
    },
    [send],
  );

  const handleTlsModeChange = (value: string) => {
    setTlsMode(value);

    if (value !== "custom") {
      updateTlsState(value);
    }
  };

  const handleCustomTlsUpdate = () => {
    updateTlsState(tlsMode, tlsCert, tlsKey);
  };

  useEffect(() => {
    if (tls) getTLSState();
  }, [getTLSState, tls]);

  if (!loaderData?.authMode) return <Navigate to="cloud" replace />;

  return (
    <div className="space-y-4">
      <SettingsPageHeader title={m.access_title()} description={m.access_description()} />

      {tls && (
        <SettingsItem
          title={m.access_https_mode_title()}
          badge="Experimental"
          description={m.access_https_description()}
        >
          <SelectMenuBasic
            size="SM"
            value={tlsMode}
            onChange={e => handleTlsModeChange(e.target.value)}
            disabled={tlsMode === "unknown"}
            options={[
              { value: "disabled", label: m.access_tls_disabled() },
              { value: "self-signed", label: m.access_tls_self_signed() },
              { value: "custom", label: m.access_tls_custom() },
            ]}
          />
        </SettingsItem>
      )}

      {tls && tlsMode === "custom" && (
        <NestedSettingsGroup className="mt-4">
          <SettingsItem
            title={m.access_tls_certificate_title()}
            description={m.access_tls_certificate_description()}
          />
          <TextAreaWithLabel
            label={m.access_certificate_label()}
            rows={3}
            placeholder={"-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----"}
            value={tlsCert}
            onChange={e => setTlsCert(e.target.value)}
          />
          <TextAreaWithLabel
            label={m.access_private_key_label()}
            description={m.access_private_key_description()}
            rows={3}
            placeholder={"-----BEGIN PRIVATE KEY-----\n...\n-----END PRIVATE KEY-----"}
            value={tlsKey}
            onChange={e => setTlsKey(e.target.value)}
          />
          <div className="flex items-center gap-x-2">
            <Button
              size="SM"
              theme="primary"
              text={m.access_update_tls_settings()}
              onClick={handleCustomTlsUpdate}
            />
          </div>
        </NestedSettingsGroup>
      )}

      <SettingsItem
        title={m.access_authentication_mode_title()}
        description={
          loaderData.authMode === "password"
            ? m.access_auth_mode_password()
            : m.access_auth_mode_no_password()
        }
      >
        {loaderData.authMode === "password" ? (
          <Button
            size="SM"
            theme="light"
            text={m.access_disable_protection()}
            onClick={() => {
              navigateTo("./local-auth", { state: { init: "deletePassword" } });
            }}
          />
        ) : (
          <Button
            size="SM"
            theme="light"
            text={m.access_enable_password()}
            onClick={() => {
              navigateTo("./local-auth", { state: { init: "createPassword" } });
            }}
          />
        )}
      </SettingsItem>

      {loaderData.authMode === "password" && (
        <SettingsItem
          title={m.access_session_timeout_title()}
          description={m.access_session_timeout_description()}
        >
          <SelectMenuBasic
            size="SM"
            value={sessionTimeout}
            onChange={e => handleSessionTimeoutChange(e.target.value)}
            options={sessionTimeoutOptions(sessionTimeout)}
          />
        </SettingsItem>
      )}

      {loaderData.authMode === "password" && (
        <SettingsItem
          title={m.access_change_password_title()}
          description={m.access_change_password_description()}
        >
          <Button
            size="SM"
            theme="light"
            text={m.access_change_password_button()}
            onClick={() => {
              navigateTo("./local-auth", { state: { init: "updatePassword" } });
            }}
          />
        </SettingsItem>
      )}
    </div>
  );
}

SettingsAccessIndexRoute.loader = loader;
