import { useCallback, useEffect, useState } from "react";

import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { Button } from "@components/Button";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

export function UsbEmulationSetting() {
  const { send } = useJsonRpc();
  const [enabled, setEnabled] = useState(false);

  const load = useCallback(() => {
    send("getUsbEmulationState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setEnabled(resp.result as boolean);
    });
  }, [send]);

  useEffect(load, [load]);

  const toggle = () => {
    const next = !enabled;
    send("setUsbEmulationState", { enabled: next }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        const error = resp.error.data || m.unknown_error();
        notifications.error(
          next
            ? m.advanced_error_usb_emulation_enable({ error })
            : m.advanced_error_usb_emulation_disable({ error }),
        );
        return;
      }
      setEnabled(next);
      load();
    });
  };

  return (
    <SettingsSection>
      <SettingsItem
        title={m.advanced_usb_emulation_title()}
        description={m.advanced_usb_emulation_description()}
        action={
          <Button
            size="SM"
            theme="light"
            text={enabled ? m.advanced_disable_usb_emulation() : m.advanced_enable_usb_emulation()}
            onClick={toggle}
          />
        }
      />
    </SettingsSection>
  );
}
