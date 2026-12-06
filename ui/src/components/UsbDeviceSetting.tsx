import { useCallback, useEffect, useState } from "react";

import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { type MouseMode, useCapability, useMouseStore, useUiStore } from "@hooks/stores";
import { m } from "@localizations/messages.js";
import { SettingsItem } from "@components/SettingsItem";
import Checkbox from "@components/Checkbox";
import { Button } from "@components/Button";
import { SelectMenuBasic } from "@components/SelectMenuBasic";
import { SettingsSectionHeader } from "@components/SettingsSectionHeader";
import Fieldset from "@components/Fieldset";
import { UsbDeviceFixes, syncMouseMode, useUsbDeviceSwitch } from "@components/UsbDeviceFixes";
import notifications from "@/notifications";
import { sleep } from "@/utils";

export interface USBConfig {
  vendor_id: string;
  product_id: string;
  serial_number: string;
  manufacturer: string;
  product: string;
}

export interface UsbDeviceConfig {
  keyboard: boolean;
  absolute_mouse: boolean;
  relative_mouse: boolean;
  mass_storage: boolean;
  serial_console: boolean;
  audio: boolean;
  camera: boolean;
  microphone: boolean;
}

const defaultUsbDeviceConfig: UsbDeviceConfig = {
  keyboard: true,
  absolute_mouse: true,
  relative_mouse: false,
  mass_storage: true,
  serial_console: false,
  audio: true,
  camera: false,
  microphone: false,
};

const usbPresets = [
  {
    label: m.usb_device_keyboard_mouse_mass_storage_and_audio(),
    value: "default",
    config: {
      keyboard: true,
      absolute_mouse: true,
      relative_mouse: false,
      mass_storage: true,
      serial_console: false,
      audio: true,
      camera: false,
      microphone: false,
    },
  },
  {
    label: m.usb_device_keyboard_only(),
    value: "keyboard_only",
    config: {
      keyboard: true,
      absolute_mouse: false,
      relative_mouse: false,
      mass_storage: false,
      serial_console: false,
      audio: false,
      camera: false,
      microphone: false,
    },
  },
  {
    label: m.usb_device_custom(),
    value: "custom",
  },
];

const mouseOn = (devices: UsbDeviceConfig) => devices.absolute_mouse || devices.relative_mouse;

const withMouse = (devices: UsbDeviceConfig, on: boolean, mode: MouseMode): UsbDeviceConfig => ({
  ...devices,
  absolute_mouse: on && mode === "absolute",
  relative_mouse: on && mode === "relative",
});

const samePreset = (a: UsbDeviceConfig, b: UsbDeviceConfig) =>
  mouseOn(a) === mouseOn(b) &&
  (Object.keys(a) as (keyof UsbDeviceConfig)[]).every(
    key => key === "absolute_mouse" || key === "relative_mouse" || a[key] === b[key],
  );

export function UsbDeviceSetting() {
  const usbSerial = useCapability("usb_serial");
  const { send } = useJsonRpc();
  const [loading, setLoading] = useState(false);
  const { setUsbSerialConsoleEnabled } = useUiStore();
  const mouseMode = useMouseStore(state => state.mouseMode);

  const [usbDeviceConfig, setUsbDeviceConfig] = useState<UsbDeviceConfig>(defaultUsbDeviceConfig);
  const [savedConfig, setSavedConfig] = useState<UsbDeviceConfig>(defaultUsbDeviceConfig);
  const [selectedPreset, setSelectedPreset] = useState<string>("default");

  const syncUsbDeviceConfig = useCallback(() => {
    send("getUsbDevices", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        console.error("Failed to load USB devices:", resp.error);
        notifications.error(
          m.usb_device_failed_load({ error: String(resp.error.data || m.unknown_error()) }),
        );
      } else {
        const usbConfigState = {
          ...defaultUsbDeviceConfig,
          ...(resp.result as UsbDeviceConfig),
        };
        setUsbDeviceConfig(usbConfigState);
        setSavedConfig(usbConfigState);
        syncMouseMode(usbConfigState);
        setUsbSerialConsoleEnabled(usbConfigState.serial_console);

        // Set the appropriate preset based on current config
        const matchingPreset = usbPresets.find(
          preset => preset.config && samePreset(preset.config, usbConfigState),
        );

        setSelectedPreset(matchingPreset ? matchingPreset.value : "custom");
      }
    });
  }, [send, setUsbSerialConsoleEnabled]);

  const onApplied = useCallback(() => {
    setLoading(true);
    void sleep(2000).then(() => {
      setLoading(false);
      syncUsbDeviceConfig();
      notifications.success(m.usb_device_updated());
    });
  }, [syncUsbDeviceConfig]);
  const usb = useUsbDeviceSwitch(onApplied);
  const { check, apply, dismiss } = usb;

  const changedDevices = useCallback(
    (devices: UsbDeviceConfig) =>
      (Object.keys(devices) as (keyof UsbDeviceConfig)[]).filter(
        key => devices[key] !== savedConfig[key],
      ),
    [savedConfig],
  );

  const handleUsbConfigChange = useCallback(
    (devices: UsbDeviceConfig) => {
      setUsbDeviceConfig(devices);
      check(devices, changedDevices(devices), apply);
    },
    [check, apply, changedDevices],
  );

  const onUsbConfigItemChange = useCallback(
    (key: keyof UsbDeviceConfig) => (e: React.ChangeEvent<HTMLInputElement>) => {
      const devices = { ...usbDeviceConfig, [key]: e.target.checked };
      setUsbDeviceConfig(devices);
      check(devices, changedDevices(devices));
    },
    [usbDeviceConfig, check, changedDevices],
  );

  const onMouseChange = useCallback(
    (e: React.ChangeEvent<HTMLInputElement>) => {
      const devices = withMouse(usbDeviceConfig, e.target.checked, mouseMode);
      setUsbDeviceConfig(devices);
      check(devices, changedDevices(devices));
    },
    [usbDeviceConfig, mouseMode, check, changedDevices],
  );

  const fixes = (
    <UsbDeviceFixes
      usb={{
        ...usb,
        dismiss: () => {
          dismiss();
          syncUsbDeviceConfig();
        },
      }}
    />
  );

  const handlePresetChange = useCallback(
    (e: React.ChangeEvent<HTMLSelectElement>) => {
      const newPreset = e.target.value;
      setSelectedPreset(newPreset);

      if (newPreset !== "custom") {
        const presetConfig = usbPresets.find(preset => preset.value === newPreset)?.config;

        if (presetConfig) {
          handleUsbConfigChange(withMouse(presetConfig, mouseOn(presetConfig), mouseMode));
        }
      }
    },
    [handleUsbConfigChange, mouseMode],
  );

  useEffect(() => {
    syncUsbDeviceConfig();
  }, [syncUsbDeviceConfig]);

  return (
    <Fieldset disabled={loading || usb.busy} className="space-y-4">
      <div className="h-px w-full bg-slate-800/10 dark:bg-slate-300/20" />

      <SettingsSectionHeader
        title={m.usb_device_title()}
        description={m.usb_device_description()}
      />

      <SettingsItem
        loading={loading}
        title={m.usb_device_classes_title()}
        description={m.usb_device_classes_description()}
      >
        <SelectMenuBasic
          size="SM"
          label=""
          className="max-w-[292px]"
          value={selectedPreset}
          fullWidth
          onChange={handlePresetChange}
          options={usbPresets}
        />
      </SettingsItem>

      {selectedPreset !== "custom" && fixes}

      {selectedPreset === "custom" && (
        <div className="ml-2 border-l border-slate-800/10 pl-4 dark:border-slate-300/20">
          <div className="space-y-4">
            <div className="space-y-4">
              <SettingsItem
                title={m.usb_device_enable_keyboard_title()}
                description={m.usb_device_enable_keyboard_description()}
              >
                <Checkbox
                  checked={usbDeviceConfig.keyboard}
                  onChange={onUsbConfigItemChange("keyboard")}
                />
              </SettingsItem>
            </div>
            <div className="space-y-4">
              <SettingsItem
                title={m.mouse_title()}
                description={
                  mouseMode === "relative" ? m.mouse_mode_relative() : m.mouse_mode_absolute()
                }
              >
                <Checkbox
                  data-testid="usb-device-mouse"
                  checked={mouseOn(usbDeviceConfig)}
                  onChange={onMouseChange}
                />
              </SettingsItem>
            </div>
            <div className="space-y-4">
              <SettingsItem
                title={m.usb_device_enable_mass_storage_title()}
                description={m.usb_device_enable_mass_storage_description()}
              >
                <Checkbox
                  checked={usbDeviceConfig.mass_storage}
                  onChange={onUsbConfigItemChange("mass_storage")}
                />
              </SettingsItem>
            </div>
            <div className="space-y-4">
              <SettingsItem
                title={m.usb_device_enable_audio_title()}
                description={m.usb_device_enable_audio_description()}
              >
                <Checkbox
                  checked={usbDeviceConfig.audio}
                  onChange={onUsbConfigItemChange("audio")}
                />
              </SettingsItem>
            </div>
            <div className="space-y-4">
              <SettingsItem
                title={m.usb_device_enable_camera_title()}
                description={m.usb_device_enable_camera_description()}
              >
                <Checkbox
                  data-testid="usb-device-camera"
                  checked={usbDeviceConfig.camera}
                  onChange={onUsbConfigItemChange("camera")}
                />
              </SettingsItem>
            </div>
            <div className="space-y-4">
              <SettingsItem
                title={m.usb_device_enable_microphone_title()}
                description={m.usb_device_enable_microphone_description()}
              >
                <Checkbox
                  data-testid="usb-device-microphone"
                  checked={usbDeviceConfig.microphone}
                  onChange={onUsbConfigItemChange("microphone")}
                />
              </SettingsItem>
            </div>
            {usbSerial && (
              <div className="space-y-4">
                <SettingsItem
                  title={m.usb_device_enable_serial_console_title()}
                  description={m.usb_device_enable_serial_console_description()}
                >
                  <Checkbox
                    data-testid="usb-device-serial-console"
                    checked={usbDeviceConfig.serial_console}
                    onChange={onUsbConfigItemChange("serial_console")}
                  />
                </SettingsItem>
              </div>
            )}
          </div>
          <div className="mt-6">{fixes}</div>
          <div className="mt-6 flex gap-x-2">
            <Button
              size="SM"
              loading={loading || usb.busy}
              disabled={!!usb.choice}
              theme="primary"
              text={m.usb_device_update_classes()}
              data-testid="usb-device-update"
              onClick={() => handleUsbConfigChange(usbDeviceConfig)}
            />
            <Button
              size="SM"
              theme="light"
              text={m.usb_device_restore_default()}
              data-testid="usb-device-restore-default"
              onClick={() =>
                handleUsbConfigChange(withMouse(defaultUsbDeviceConfig, true, mouseMode))
              }
            />
          </div>
        </div>
      )}
    </Fieldset>
  );
}
