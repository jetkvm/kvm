import { useEffect, useRef } from "react";

import notifications from "@/notifications";
import { Button } from "@components/Button";
import { Panel } from "@components/Card";
import { ATXPowerControl } from "@components/extensions/ATXPowerControl";
import { DCPowerControl } from "@components/extensions/DCPowerControl";
import { HdmiSwitchControl } from "@components/extensions/HdmiSwitchControl";
import { SerialConsole } from "@components/extensions/SerialConsole";
import { usePopoverClose } from "@components/Popover";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { useUiStore } from "@hooks/stores";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";

interface Extension {
  id: string;
  name: string;
  description: string;
}

const AVAILABLE_EXTENSIONS: Extension[] = [
  {
    id: "atx-power",
    name: m.extensions_atx_power_control(),
    description: m.extensions_atx_power_control_description(),
  },
  {
    id: "dc-power",
    name: m.extensions_dc_power_control(),
    description: m.extensions_dc_power_control_description(),
  },
  {
    id: "hdmi-switch",
    name: m.hdmi_switch(),
    description: m.hdmi_switch_description(),
  },
  {
    id: "serial-console",
    name: m.extension_serial_console(),
    description: m.extension_serial_console_description(),
  },
];

export default function ExtensionPopover() {
  const { send } = useJsonRpc();
  const activeExtensionId = useUiStore(state => state.activeExtension);
  const setActiveExtension = useUiStore(state => state.setActiveExtension);
  const activeExtension = AVAILABLE_EXTENSIONS.find(ext => ext.id === activeExtensionId) ?? null;
  const usbSerialConsole = useUiStore(state => state.usbSerialConsoleEnabled);
  const setTerminalType = useUiStore(state => state.setTerminalType);
  const close = usePopoverClose();

  const changed = useRef(false);

  // Load active extension on component mount
  useEffect(() => {
    send("getActiveExtension", {}, (resp: JsonRpcResponse) => {
      if (!("error" in resp) && !changed.current) setActiveExtension(resp.result as string);
    });
  }, [send, setActiveExtension]);

  const handleSetActiveExtension = (extension: Extension | null) => {
    changed.current = true;
    send("setActiveExtension", { extensionId: extension?.id || "" }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.extension_popover_set_error_notification({
            error: resp.error.data || m.unknown_error(),
          }),
        );
        send("getActiveExtension", {}, (current: JsonRpcResponse) => {
          if (!("error" in current)) setActiveExtension(current.result as string);
        });
        return;
      }
      setActiveExtension(extension?.id ?? "");
    });
  };

  const unload = (
    <div className="flex items-center justify-end gap-x-2">
      <Button
        size="SM"
        theme="light"
        text={m.extension_popover_unload_extension()}
        onClick={() => handleSetActiveExtension(null)}
      />
    </div>
  );

  return (
    <Panel>
      <div data-stagger className="space-y-4 p-4">
        {activeExtension ? (
          activeExtension.id === "serial-console" ? (
            <SerialConsole footer={unload} />
          ) : activeExtension.id === "hdmi-switch" ? (
            <>
              <HdmiSwitchControl />
              {unload}
            </>
          ) : (
            <>
              {activeExtension.id === "atx-power" ? <ATXPowerControl /> : <DCPowerControl />}
              {unload}
            </>
          )
        ) : (
          <>
            <SettingsPageHeader
              title={m.extensions_popover_extensions()}
              description={m.extension_popover_load_and_manage_extensions()}
            />
            <div className="divide-y divide-line rounded-xl bg-surface">
              {AVAILABLE_EXTENSIONS.map(extension => (
                <div
                  key={extension.id}
                  className="flex items-center justify-between gap-x-3 px-4 py-3"
                >
                  <div className="min-w-0 space-y-0.5">
                    <p className="text-[13px] leading-5 font-medium text-ink">{extension.name}</p>
                    <p className="text-[12.5px] leading-[18px] text-ink-muted">
                      {extension.description}
                    </p>
                  </div>
                  <Button
                    size="XS"
                    theme="light"
                    text={m.load()}
                    onClick={() => handleSetActiveExtension(extension)}
                  />
                </div>
              ))}
            </div>
          </>
        )}
        {usbSerialConsole && (
          <div className="flex items-center justify-between gap-x-3 rounded-xl bg-surface px-4 py-3">
            <div className="min-w-0 space-y-0.5">
              <p className="text-[13px] leading-5 font-medium text-ink">
                {m.extension_usb_serial_console()}
              </p>
              <p className="text-[12.5px] leading-[18px] text-ink-muted">
                {m.usb_device_enable_serial_console_description()}
              </p>
            </div>
            <Button
              size="XS"
              theme="light"
              text={m.extension_usb_serial_console_open()}
              onClick={() => {
                setTerminalType("cdcacm");
                close();
              }}
            />
          </div>
        )}
      </div>
    </Panel>
  );
}
