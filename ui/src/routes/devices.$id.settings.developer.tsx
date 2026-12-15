import { useCallback, useEffect, useState } from "react";

import { useCapability, useDeviceStore, useSettingsStore } from "@hooks/stores";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { LinkButton } from "@components/Button";
import { SshArt, VersionArt } from "@components/LinkCardArt";
import { LinkCard, LinkCards } from "@components/LinkCard";
import { ConfirmDialog, DialogList } from "@components/ConfirmDialog";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import { Select } from "@components/Select";
import { isOnDevice } from "@/main";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

export default function SettingsDeveloperRoute() {
  const { send } = useJsonRpc();

  const { setDeveloperMode } = useSettingsStore();
  const [defaultLogLevel, setDefaultLogLevel] = useState<string>("WARN");
  const [showLoopbackWarning, setShowLoopbackWarning] = useState(false);
  const [localLoopbackOnly, setLocalLoopbackOnly] = useState(false);
  const settings = useSettingsStore();
  const shell = useCapability("shell");
  const localLoopback = useCapability("local_loopback");
  const logLevel = useCapability("log_level");
  const deviceAppVersion = useDeviceStore(state => state.appVersion);
  // Both arrive when the RPC channel opens; until then the device may have a shell.
  const reported =
    useDeviceStore(state => state.capabilities !== null) && deviceAppVersion !== null;
  const systemVersion = useDeviceStore(state => state.systemVersion);
  const sshAccess = shell && settings.developerMode && isOnDevice;
  const versionInstall = shell ? settings.developerMode : reported;

  useEffect(() => {
    if (!shell) return;
    send("getDevModeState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      const result = resp.result as { enabled: boolean };
      setDeveloperMode(result.enabled);
    });
  }, [send, setDeveloperMode, shell]);

  useEffect(() => {
    if (!localLoopback) return;
    send("getLocalLoopbackOnly", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setLocalLoopbackOnly(resp.result as boolean);
    });
  }, [send, localLoopback]);

  useEffect(() => {
    if (!logLevel) return;
    send("getDefaultLogLevel", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setDefaultLogLevel(resp.result as string);
    });
  }, [send, logLevel]);

  const handleDevModeChange = useCallback(
    (developerMode: boolean) => {
      send("setDevModeState", { enabled: developerMode }, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          notifications.error(
            m.advanced_error_set_dev_mode({ error: resp.error.data || m.unknown_error() }),
          );
          return;
        }
        setDeveloperMode(developerMode);
      });
    },
    [send, setDeveloperMode],
  );

  const applyLoopbackOnlyMode = useCallback(
    (enabled: boolean) => {
      send("setLocalLoopbackOnly", { enabled }, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          notifications.error(
            enabled
              ? m.advanced_error_loopback_enable({ error: resp.error.data || m.unknown_error() })
              : m.advanced_error_loopback_disable({ error: resp.error.data || m.unknown_error() }),
          );
          return;
        }
        setLocalLoopbackOnly(enabled);
        if (enabled) {
          notifications.success(m.advanced_success_loopback_enabled());
        } else {
          notifications.success(m.advanced_success_loopback_disabled());
        }
      });
    },
    [send, setLocalLoopbackOnly],
  );

  const handleLoopbackOnlyModeChange = useCallback(
    (enabled: boolean) => {
      // If trying to enable loopback-only mode, show warning first
      if (enabled) {
        setShowLoopbackWarning(true);
      } else {
        // If disabling, just proceed
        applyLoopbackOnlyMode(false);
      }
    },
    [applyLoopbackOnlyMode, setShowLoopbackWarning],
  );

  const confirmLoopbackModeEnable = useCallback(() => {
    applyLoopbackOnlyMode(true);
    setShowLoopbackWarning(false);
  }, [applyLoopbackOnlyMode, setShowLoopbackWarning]);

  return (
    <>
      <SettingsPageHeader title={m.settings_developer()} description={m.developer_description()} />

      {shell && (
        <SettingsSection>
          <SettingsItem
            title={m.advanced_developer_mode_title()}
            description={m.advanced_developer_mode_description()}
          >
            <Switch
              checked={settings.developerMode}
              onChange={e => handleDevModeChange(e.target.checked)}
            />
          </SettingsItem>
        </SettingsSection>
      )}

      {(sshAccess || versionInstall) && (
        <LinkCards>
          {sshAccess && (
            <LinkCard
              to="ssh"
              title={m.advanced_ssh_access_title()}
              description={m.advanced_ssh_access_description()}
              art={<SshArt />}
            />
          )}
          {versionInstall && (
            <LinkCard
              to="version"
              title={m.advanced_version_update_title()}
              description={m.advanced_version_update_description()}
              art={<VersionArt current={deviceAppVersion || systemVersion} />}
            />
          )}
        </LinkCards>
      )}

      {localLoopback && (
        <SettingsSection>
          <SettingsItem
            title={m.advanced_loopback_only_title()}
            description={m.advanced_loopback_only_description()}
          >
            <Switch
              checked={localLoopbackOnly}
              onChange={e => handleLoopbackOnlyModeChange(e.target.checked)}
            />
          </SettingsItem>
        </SettingsSection>
      )}

      <SettingsSection>
        <SettingsItem
          title={m.advanced_troubleshooting_mode_title()}
          description={m.advanced_troubleshooting_mode_description()}
        >
          <Switch
            defaultChecked={settings.debugMode}
            onChange={e => {
              settings.setDebugMode(e.target.checked);
            }}
          />
        </SettingsItem>

        {settings.debugMode && (
          <>
            {logLevel && (
              <SettingsItem
                title={m.advanced_troubleshooting_log_level_title()}
                description={m.advanced_troubleshooting_log_level_description()}
              >
                <Select
                  size="SM"
                  value={defaultLogLevel}
                  options={[
                    { label: m.advanced_log_level_error(), value: "ERROR" },
                    { label: m.advanced_log_level_warning(), value: "WARN" },
                    { label: m.advanced_log_level_info(), value: "INFO" },
                    { label: m.advanced_log_level_debug(), value: "DEBUG" },
                    { label: m.advanced_log_level_trace(), value: "TRACE" },
                  ]}
                  onChange={next => {
                    const level = next;
                    const previousLevel = defaultLogLevel;
                    setDefaultLogLevel(level);
                    send("setDefaultLogLevel", { level }, (resp: JsonRpcResponse) => {
                      if ("error" in resp) {
                        setDefaultLogLevel(previousLevel);
                        notifications.error(
                          m.advanced_error_set_log_level({
                            error: resp.error.data || m.unknown_error(),
                          }),
                        );
                        return;
                      }
                    });
                  }}
                />
              </SettingsItem>
            )}

            <SettingsItem
              title={m.advanced_download_diagnostics_title()}
              description={m.advanced_download_diagnostics_description()}
              action={
                <LinkButton
                  to="/diagnostics"
                  reloadDocument
                  download
                  size="SM"
                  theme="light"
                  text={m.advanced_download_diagnostics_button()}
                />
              }
            />
          </>
        )}
      </SettingsSection>

      <ConfirmDialog
        open={showLoopbackWarning}
        onClose={() => {
          setShowLoopbackWarning(false);
        }}
        title={m.advanced_loopback_warning_title()}
        description={m.advanced_loopback_warning_description()}
        variant="warning"
        confirmText={m.advanced_loopback_warning_confirm()}
        onConfirm={confirmLoopbackModeEnable}
      >
        <DialogList
          title={m.advanced_loopback_warning_before()}
          items={[m.advanced_loopback_warning_ssh(), m.advanced_loopback_warning_cloud()]}
        />
      </ConfirmDialog>
    </>
  );
}
