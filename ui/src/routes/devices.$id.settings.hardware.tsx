import { useEffect, useState } from "react";

import { BacklightSettings, useSettingsStore } from "@hooks/stores";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import {
  DisplayScheduleTimezone,
  DisplayWindowSetting,
  useDisplaySchedule,
} from "@components/DisplayScheduleSetting";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

export default function SettingsHardwareRoute() {
  const { send } = useJsonRpc();
  const settings = useSettingsStore();
  const { setDisplayRotation } = useSettingsStore();
  const [powerSavingEnabled, setPowerSavingEnabled] = useState(false);

  const handleDisplayRotationChange = (rotation: string) => {
    setDisplayRotation(rotation);

    send("setDisplayRotation", { params: { rotation } }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.hardware_display_orientation_error({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      notifications.success(m.hardware_display_orientation_success());
    });
  };

  const { backlightSettings, setBacklightSettings } = useSettingsStore();
  const schedule = useDisplaySchedule();

  const handleBacklightSettingsChange = (settings: BacklightSettings) => {
    // If the user has set the display to dim after it turns off, set the dim_after
    // value to never.
    if (settings.dim_after > settings.off_after && settings.off_after != 0) {
      settings.dim_after = 0;
    }

    setBacklightSettings(settings);
    handleBacklightSettingsSave(settings);
  };

  const handleBacklightSettingsSave = (backlightSettings: BacklightSettings) => {
    send("setBacklightSettings", { params: backlightSettings }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.hardware_backlight_settings_error({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      notifications.success(m.hardware_backlight_settings_success());
    });
  };

  const handleBacklightMaxBrightnessChange = (max_brightness: number) => {
    const settings = { ...backlightSettings, max_brightness };
    handleBacklightSettingsChange(settings);
  };

  const handleBacklightDimAfterChange = (dim_after: number) => {
    const settings = { ...backlightSettings, dim_after };
    handleBacklightSettingsChange(settings);
  };

  const handleBacklightOffAfterChange = (off_after: number) => {
    const settings = { ...backlightSettings, off_after };
    handleBacklightSettingsChange(settings);
  };

  const handlePowerSavingChange = (enabled: boolean) => {
    setPowerSavingEnabled(enabled);
    const duration = enabled ? 90 : -1;
    send("setVideoSleepMode", { duration }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.hardware_power_saving_failed_error({ error: resp.error.data || m.unknown_error() }),
        );
        setPowerSavingEnabled(!enabled); // Attempt to revert on error
        return;
      }
      notifications.success(
        enabled ? m.hardware_power_saving_enabled() : m.hardware_power_saving_disabled(),
      );
    });
  };

  useEffect(() => {
    send("getBacklightSettings", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        return notifications.error(
          m.hardware_backlight_settings_get_error({ error: resp.error.data || m.unknown_error() }),
        );
      }
      const result = resp.result as BacklightSettings;
      setBacklightSettings(result);
    });
  }, [send, setBacklightSettings]);

  useEffect(() => {
    send("getVideoSleepMode", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        console.error("Failed to get power saving mode:", resp.error);
        return;
      }
      const result = resp.result as { enabled: boolean; duration: number };
      setPowerSavingEnabled(result.duration >= 0);
    });
  }, [send]);

  useEffect(() => {
    send("getDisplayRotation", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        console.error("Failed to get display rotation:", resp.error);
        return;
      }
      const result = resp.result as { rotation: string };
      setDisplayRotation(result.rotation);
    });
  }, [send, setDisplayRotation]);

  return (
    <>
      <SettingsPageHeader
        title={m.settings_screen_and_power()}
        description={m.hardware_page_description()}
      />

      <SettingsSection footer={m.hardware_display_schedule_note()}>
        <SettingsItem
          title={m.hardware_display_orientation_title()}
          description={m.hardware_display_orientation_description()}
        >
          <Select
            size="SM"
            value={settings.displayRotation.toString()}
            options={[
              { value: "270", label: m.hardware_display_orientation_normal() },
              { value: "90", label: m.hardware_display_orientation_inverted() },
            ]}
            onChange={next => {
              handleDisplayRotationChange(next);
            }}
          />
        </SettingsItem>
        <SettingsItem title={m.hardware_display_brightness_title()}>
          <Select
            size="SM"
            value={backlightSettings.max_brightness.toString()}
            options={[
              { value: "0", label: m.hardware_display_brightness_off() },
              { value: "10", label: m.hardware_display_brightness_low() },
              { value: "35", label: m.hardware_display_brightness_medium() },
              { value: "64", label: m.hardware_display_brightness_high() },
            ]}
            onChange={next => {
              handleBacklightMaxBrightnessChange(Number.parseInt(next));
            }}
          />
        </SettingsItem>
        {backlightSettings.max_brightness != 0 && (
          <>
            <SettingsItem title={m.hardware_dim_display_after_title()}>
              <Select
                size="SM"
                value={backlightSettings.dim_after.toString()}
                options={[
                  { value: "0", label: m.hardware_time_never() },
                  { value: "60", label: m.hardware_time_1_minute() },
                  { value: "120", label: m.hardware_time_2_minutes() },
                  { value: "300", label: m.hardware_time_5_minutes() },
                  { value: "600", label: m.hardware_time_10_minutes() },
                  { value: "1800", label: m.hardware_time_30_minutes() },
                  { value: "3600", label: m.hardware_time_1_hour() },
                ]}
                onChange={next => {
                  handleBacklightDimAfterChange(Number.parseInt(next));
                }}
              />
            </SettingsItem>
            <DisplayWindowSetting
              name="dim"
              title={m.hardware_display_schedule_dim_between_title()}
              state={schedule}
            />
            <SettingsItem title={m.hardware_turn_off_display_after_title()}>
              <Select
                size="SM"
                value={backlightSettings.off_after.toString()}
                options={[
                  { value: "0", label: m.hardware_time_never() },
                  { value: "300", label: m.hardware_time_5_minutes() },
                  { value: "600", label: m.hardware_time_10_minutes() },
                  { value: "1800", label: m.hardware_time_30_minutes() },
                  { value: "3600", label: m.hardware_time_1_hour() },
                ]}
                onChange={next => {
                  handleBacklightOffAfterChange(Number.parseInt(next));
                }}
              />
            </SettingsItem>
            <DisplayWindowSetting
              name="off"
              title={m.hardware_display_schedule_off_between_title()}
              state={schedule}
            />
            <DisplayScheduleTimezone state={schedule} />
          </>
        )}
      </SettingsSection>

      <SettingsSection
        title={m.hardware_power_saving_title()}
        description={m.hardware_power_saving_description()}
      >
        <SettingsItem
          badge={m.experimental()}
          title={m.hardware_power_saving_hdmi_sleep_title()}
          description={m.hardware_power_saving_hdmi_sleep_description()}
        >
          <Switch
            checked={powerSavingEnabled}
            onChange={e => handlePowerSavingChange(e.target.checked)}
          />
        </SettingsItem>
      </SettingsSection>
    </>
  );
}
