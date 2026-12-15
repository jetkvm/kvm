import { useCallback, useEffect, useRef, useState } from "react";
import { type LocalAccess, type TailscaleStatus, useCapability } from "@hooks/stores";
import { Navigate, useLoaderData, type LoaderFunction } from "react-router";

import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { JsonRpcRequest, JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { Button } from "@components/Button";
import Checkbox from "@components/Checkbox";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { SelectMenuBasic } from "@components/SelectMenuBasic";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { NestedSettingsGroup } from "@components/NestedSettingsGroup";
import {
  certState,
  type TailscaleCertState,
  TailscaleHttpsDialog,
  TailscaleHttpsState,
  tailnetName,
  tailnetState,
} from "@components/TailscaleHttps";
import { TextAreaWithLabel } from "@components/TextArea";
import api from "@/api";
import notifications from "@/notifications";
import { DEVICE_API } from "@/ui.config";
import { isOnDevice } from "@/main";
import { m } from "@localizations/messages.js";

import { LocalDevice } from "./devices.$id";

export interface TLSState {
  mode: "self-signed" | "custom" | "disabled" | "tailscale";
  certificate?: string;
  privateKey?: string;
  tailscale?: TailscaleCertState;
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

  const [tlsMode, setTlsMode] = useState<string>("unknown");
  const [savedTlsMode, setSavedTlsMode] = useState("unknown");
  const [tailscaleCert, setTailscaleCert] = useState<TailscaleCertState | undefined>();
  const [tailscaleStatus, setTailscaleStatus] = useState<TailscaleStatus | null>(null);
  const [confirmTailscale, setConfirmTailscale] = useState(false);
  const [localAccess, setLocalAccess] = useState<LocalAccess | null>(null);
  const [confirmLocalAccessOff, setConfirmLocalAccessOff] = useState(false);
  const [isSavingLocalAccess, setIsSavingLocalAccess] = useState(false);
  const localAccessEvents = useRef(0);

  const onEvent = useCallback((event: JsonRpcRequest) => {
    if (event.method === "localAccess") {
      localAccessEvents.current++;
      setLocalAccess(event.params as LocalAccess);
    } else if (event.method === "tlsState") {
      setTailscaleCert((event.params as TLSState).tailscale);
    } else if (event.method === "tailscaleStatus") {
      setTailscaleStatus(event.params as TailscaleStatus);
    }
  }, []);
  const { send } = useJsonRpc(onEvent);

  const tls = useCapability("tls");
  const [tlsCert, setTlsCert] = useState<string>("");
  const [tlsKey, setTlsKey] = useState<string>("");
  const [sessionTimeout, setSessionTimeout] = useState<string>("0");
  const [hostnames, setHostnames] = useState<string | null>(null);

  useEffect(() => {
    send("getLocalAuthSessionTimeout", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setSessionTimeout(String(resp.result as number));
    });
  }, [send]);

  useEffect(() => {
    const eventsBefore = localAccessEvents.current;
    send("getLocalAccess", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp || localAccessEvents.current !== eventsBefore) return;
      setLocalAccess(resp.result as LocalAccess);
    });
  }, [send]);

  const changeLocalAccess = async (enabled: boolean) => {
    setIsSavingLocalAccess(true);
    const sent = await send("setLocalAccess", { enabled }, (resp: JsonRpcResponse) => {
      setIsSavingLocalAccess(false);
      setConfirmLocalAccessOff(false);
      if ("error" in resp) {
        notifications.error(
          m.access_local_access_update_failed({
            error: resp.error.data || resp.error.message || m.unknown_error(),
          }),
        );
      }
    });
    if (!sent) {
      setIsSavingLocalAccess(false);
      setConfirmLocalAccessOff(false);
    }
  };

  const hostnamesRead = useRef(0);
  useEffect(() => {
    const read = ++hostnamesRead.current;
    setHostnames(null);
    send("getExtraHostnames", {}, (resp: JsonRpcResponse) => {
      if (read !== hostnamesRead.current) return;
      if ("error" in resp) return console.error(resp.error);
      setHostnames((resp.result as string[]).join("\n"));
    });
  }, [send]);

  const saveExtraHostnames = () => {
    if (hostnames === null) return;
    hostnamesRead.current++;
    const list = hostnames
      .split("\n")
      .map(name => name.trim())
      .filter(name => name !== "");
    send("setExtraHostnames", { hostnames: list }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.access_failed_update_extra_hostnames({
            error: resp.error.data || resp.error.message || m.unknown_error(),
          }),
        );
        return;
      }
      hostnamesRead.current++;
      setHostnames((resp.result as string[]).join("\n"));
      notifications.success(m.access_extra_hostnames_updated());
    });
  };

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

  const tlsRead = useRef(0);
  const getTLSState = useCallback(() => {
    const read = ++tlsRead.current;
    send("getTLSState", {}, (resp: JsonRpcResponse) => {
      if (read !== tlsRead.current) return;
      if ("error" in resp) return console.error(resp.error);
      const tlsState = resp.result as TLSState;

      setTlsMode(tlsState.mode);
      setSavedTlsMode(tlsState.mode);
      setTailscaleCert(tlsState.tailscale);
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
          setTlsMode(savedTlsMode);
          notifications.error(
            m.access_failed_update_tls({
              error: resp.error.data || m.unknown_error(),
            }),
          );
          return;
        }

        setSavedTlsMode(mode);
        if (mode === "tailscale") {
          getTLSState();
          return;
        }
        notifications.success(m.access_tls_updated());
      });
    },
    [getTLSState, savedTlsMode, send],
  );

  const tailnet = tailnetState(tailscaleStatus);

  const handleTlsModeChange = (value: string) => {
    tlsRead.current++;
    setTlsMode(value);

    if (value === "tailscale") {
      if (tailnet === "ready") setConfirmTailscale(true);
    } else if (value !== "custom") {
      updateTlsState(value);
    }
  };

  const cancelTailscale = () => {
    setConfirmTailscale(false);
    if (savedTlsMode !== "tailscale") setTlsMode(savedTlsMode);
  };

  const handleCustomTlsUpdate = () => {
    updateTlsState(tlsMode, tlsCert, tlsKey);
  };

  useEffect(() => {
    if (!tls) return;
    getTLSState();
    send("getTailscaleStatus", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setTailscaleStatus(resp.result as TailscaleStatus);
    });
  }, [getTLSState, send, tls]);

  if (!loaderData?.authMode) return <Navigate to="cloud" replace />;

  return (
    <div className="space-y-4">
      <SettingsPageHeader title={m.access_title()} description={m.access_description()} />

      {localAccess && (
        <SettingsItem
          title={m.access_local_access_title()}
          description={
            <>
              <p>{m.access_local_access_description()}</p>
              {localAccess.enabled && !localAccess.remoteSession && (
                <p className="text-xs text-slate-500 dark:text-slate-400">
                  {m.access_local_access_local_session()}
                </p>
              )}
            </>
          }
        >
          <Checkbox
            aria-label={m.access_local_access_title()}
            checked={localAccess.enabled}
            disabled={isSavingLocalAccess || (localAccess.enabled && !localAccess.remoteSession)}
            onChange={e => {
              if (e.target.checked) void changeLocalAccess(true);
              else setConfirmLocalAccessOff(true);
            }}
          />
        </SettingsItem>
      )}

      <ConfirmDialog
        open={confirmLocalAccessOff}
        onClose={() => setConfirmLocalAccessOff(false)}
        variant="danger"
        title={m.access_local_access_dialog_title()}
        description={m.access_local_access_dialog_description()}
        confirmText={m.access_local_access_dialog_confirm()}
        isConfirming={isSavingLocalAccess}
        onConfirm={() => void changeLocalAccess(false)}
      />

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
              { value: "tailscale", label: m.access_tls_tailscale() },
              { value: "custom", label: m.access_tls_custom() },
            ]}
          />
        </SettingsItem>
      )}

      {tls && tlsMode === "tailscale" && (
        <NestedSettingsGroup className="mt-4">
          <TailscaleHttpsState
            facts={{
              tailnet,
              cert: savedTlsMode === "tailscale" ? certState(tailscaleCert) : "off",
              name: tailscaleCert?.domain ?? tailnetName(tailscaleStatus),
              retryAfter: tailscaleCert?.retryAfter,
              openedOnName: window.location.hostname === tailscaleCert?.domain,
            }}
            actions={{
              onTurnOn: () => setConfirmTailscale(true),
              onRetry: () => send("retryTailscaleCertificate", {}),
              onTailscaleSettings: () => navigateTo("./tailscale"),
            }}
          />
        </NestedSettingsGroup>
      )}

      <TailscaleHttpsDialog
        open={confirmTailscale}
        name={tailnetName(tailscaleStatus)}
        onClose={cancelTailscale}
        onConfirm={() => {
          setConfirmTailscale(false);
          updateTlsState("tailscale");
        }}
      />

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

      <SettingsItem
        title={m.access_extra_hostnames_title()}
        description={m.access_extra_hostnames_description()}
      />
      <TextAreaWithLabel
        id="extra-hostnames"
        label={m.access_extra_hostnames_label()}
        rows={3}
        placeholder={"kvm.example.lan"}
        value={hostnames ?? ""}
        disabled={hostnames === null}
        onChange={e => setHostnames(e.target.value)}
      />
      <div className="flex items-center gap-x-2">
        <Button
          size="SM"
          theme="primary"
          text={m.access_extra_hostnames_save()}
          disabled={hostnames === null}
          onClick={saveExtraHostnames}
        />
      </div>
    </div>
  );
}

SettingsAccessIndexRoute.loader = loader;
