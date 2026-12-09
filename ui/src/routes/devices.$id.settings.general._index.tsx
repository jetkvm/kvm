import { useState, useEffect } from "react";
import { useNavigate } from "react-router";

import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { useCapability, useFailsafeModeStore, useRTCStore } from "@hooks/stores";
import { Button } from "@components/Button";
import { ConfirmDialog, DialogList } from "@components/ConfirmDialog";
import { DeviceUpdate } from "@components/DeviceUpdate";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import notifications from "@/notifications";
import { sleep } from "@/utils";
import { m } from "@localizations/messages.js";

const REBOOT_REDIRECT_DELAY_MS = 7000;

export default function SettingsGeneralRoute({
  checkForUpdates = false,
  confirmReboot = false,
}: {
  checkForUpdates?: boolean;
  confirmReboot?: boolean;
}) {
  const { send } = useJsonRpc();
  const { navigateTo } = useDeviceUiNavigation();
  const navigate = useNavigate();
  const { setFailsafeMode } = useFailsafeModeStore();
  const [rebootOpen, setRebootOpen] = useState(false);
  const [rebooting, setRebooting] = useState(false);

  useEffect(() => {
    if (confirmReboot) setRebootOpen(true);
  }, [confirmReboot]);

  const reboot = async () => {
    setRebooting(true);
    send("reboot", { force: true });
    await sleep(REBOOT_REDIRECT_DELAY_MS);
    setFailsafeMode(false, "");
    navigateTo("/");
  };
  const [autoUpdate, setAutoUpdate] = useState(true);
  const [devChannel, setDevChannel] = useState(false);
  const [devChannelPending, setDevChannelPending] = useState(false);
  const channel = useRTCStore(state => state.rpcDataChannel);
  useEffect(() => setDevChannelPending(false), [channel]);
  // Auto-update also updates OS Services on the connected computer.
  const osServices = useCapability("os_services");
  const removableStorage = useCapability("removable_storage");
  const [confirmFactoryReset, setConfirmFactoryReset] = useState(false);
  useEffect(() => {
    send("getAutoUpdateState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setAutoUpdate(resp.result as boolean);
    });

    send("getDevChannelState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setDevChannel(resp.result as boolean);
    });
  }, [send]);

  const handleAutoUpdateChange = (enabled: boolean) => {
    send("setAutoUpdateState", { enabled }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.general_auto_update_error({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      setAutoUpdate(enabled);
    });
  };

  const handleDevChannelChange = (enabled: boolean) => {
    setDevChannelPending(true);
    void send("setDevChannelState", { enabled }, (resp: JsonRpcResponse) => {
      setDevChannelPending(false);
      if ("error" in resp) {
        notifications.error(
          m.advanced_error_set_dev_channel({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      setDevChannel(enabled);
    }).then(sent => {
      if (!sent) setDevChannelPending(false);
    });
  };

  const handleFactoryReset = () => {
    send("factoryReset", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.advanced_factory_reset_error({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      notifications.success(m.advanced_factory_reset_success());
    });
  };

  return (
    <>
      <SettingsPageHeader
        title={m.settings_this_jetkvm()}
        description={m.general_page_description()}
      />

      <SettingsSection>
        <DeviceUpdate
          checkOnOpen={checkForUpdates}
          preRelease={devChannel}
          channelPending={devChannelPending}
        />
        <SettingsItem
          title={m.general_auto_update_title()}
          description={
            osServices
              ? m.general_auto_update_description_os_services()
              : m.general_auto_update_description()
          }
        >
          <Switch
            checked={autoUpdate}
            onChange={e => {
              handleAutoUpdateChange(e.target.checked);
            }}
          />
        </SettingsItem>
        <SettingsItem
          title={m.advanced_dev_channel_title()}
          description={m.advanced_dev_channel_description()}
        >
          <Switch
            checked={devChannel}
            onChange={e => {
              handleDevChannelChange(e.target.checked);
            }}
          />
        </SettingsItem>
      </SettingsSection>

      <SettingsSection>
        <SettingsItem
          title={m.general_reboot_title()}
          description={m.general_reboot_device_description()}
          action={
            <Button
              size="SM"
              theme="light"
              text={m.general_reboot_device()}
              onClick={() => setRebootOpen(true)}
            />
          }
        />
        <SettingsItem
          title={m.advanced_factory_reset_title()}
          description={
            removableStorage
              ? m.advanced_factory_reset_description_removable_storage()
              : m.advanced_factory_reset_description()
          }
          action={
            <Button
              size="SM"
              theme="danger"
              text={m.advanced_factory_reset_button()}
              onClick={() => setConfirmFactoryReset(true)}
            />
          }
        />
      </SettingsSection>

      <ConfirmDialog
        open={rebootOpen}
        onClose={() => {
          setRebootOpen(false);
          if (confirmReboot) navigate("..");
        }}
        title={m.general_reboot_dialog_title()}
        description={m.general_reboot_description()}
        confirmText={m.general_reboot_yes_button()}
        isConfirming={rebooting}
        onConfirm={() => void reboot()}
      />

      <ConfirmDialog
        open={confirmFactoryReset}
        onClose={() => setConfirmFactoryReset(false)}
        title={m.advanced_factory_reset_dialog_title()}
        description={
          removableStorage
            ? m.advanced_factory_reset_dialog_lead_removable_storage()
            : m.advanced_factory_reset_dialog_lead()
        }
        variant="danger"
        confirmText={
          removableStorage
            ? m.advanced_factory_reset_confirm_removable_storage()
            : m.advanced_factory_reset_confirm()
        }
        onConfirm={() => {
          setConfirmFactoryReset(false);
          handleFactoryReset();
        }}
      >
        <DialogList
          title={m.advanced_factory_reset_erased()}
          items={
            removableStorage
              ? [
                  m.advanced_factory_reset_item_settings(),
                  m.advanced_factory_reset_item_wifi(),
                  m.advanced_factory_reset_item_passwords(),
                  m.advanced_factory_reset_item_cloud(),
                  m.advanced_factory_reset_item_tls(),
                ]
              : [
                  m.advanced_factory_reset_item_settings(),
                  m.advanced_factory_reset_item_images(),
                  m.advanced_factory_reset_item_tls(),
                  m.advanced_factory_reset_item_ssh(),
                ]
          }
        />
        {removableStorage && (
          <DialogList
            title={m.advanced_factory_reset_kept()}
            items={[m.advanced_factory_reset_item_tf_files()]}
          />
        )}
      </ConfirmDialog>
    </>
  );
}
