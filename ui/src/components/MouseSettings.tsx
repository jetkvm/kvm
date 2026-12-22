import { useCallback, useEffect, useRef, useState } from "react";

import notifications from "@/notifications";
import { type JigglerConfig, JigglerSetting } from "@components/JigglerSetting";
import Radio from "@components/Radio";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import {
  UsbDeviceFixes,
  usePointerTypeSwitch,
  useUsbDeviceSwitch,
} from "@components/UsbDeviceFixes";
import {
  type MouseMode,
  type PointerArea,
  type PointerType,
  useMouseMode,
  useMouseStore,
  useSettingsStore,
} from "@hooks/stores";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";

const jigglerOptions = [
  { value: "disabled", label: m.mouse_jiggler_disabled(), config: null },
  {
    value: "frequent",
    label: m.mouse_jiggler_frequent(),
    config: {
      inactivity_limit_seconds: 30,
      jitter_percentage: 25,
      schedule_cron_tab: "*/30 * * * * *",
      // We don't care about the timezone for this preset
      // timezone: "UTC",
    },
  },
  {
    value: "standard",
    label: m.mouse_jiggler_standard(),
    config: {
      inactivity_limit_seconds: 60,
      jitter_percentage: 25,
      schedule_cron_tab: "0 * * * * *",
      // We don't care about the timezone for this preset
      // timezone: "UTC",
    },
  },
  {
    value: "light",
    label: m.mouse_jiggler_light(),
    config: {
      inactivity_limit_seconds: 300,
      jitter_percentage: 25,
      schedule_cron_tab: "0 */5 * * * *",
      // We don't care about the timezone for this preset
      // timezone: "UTC",
    },
  },
] as const;

type JigglerValues = (typeof jigglerOptions)[number]["value"] | "custom";

type PointerMode = MouseMode | "pen" | "touch";

const pointerModeOptions: { mode: PointerMode; title: string; description: string }[] = [
  {
    mode: "absolute",
    title: m.mouse_mode_absolute(),
    description: m.mouse_mode_absolute_description(),
  },
  {
    mode: "relative",
    title: m.mouse_mode_relative(),
    description: m.mouse_mode_relative_description(),
  },
  { mode: "pen", title: m.mouse_mode_pen(), description: m.mouse_mode_pen_description() },
  { mode: "touch", title: m.mouse_mode_touch(), description: m.mouse_mode_touch_description() },
];

export function MouseSettings() {
  const {
    isCursorHidden,
    setCursorVisibility,
    scrollThrottling,
    setScrollThrottling,
    invertScroll,
    setInvertScroll,
    setMouseMode,
    pointerArea,
    setPointerArea,
  } = useSettingsStore();

  const mouseMode = useMouseMode();
  const mice = useMouseStore(s => s.mice);
  const pointerType = useMouseStore(s => s.pointerType);
  const requestedMode = useRef<MouseMode | null>(null);
  const requestedType = useRef<PointerType | null>(null);
  const { busy: settingType, setPointerType } = usePointerTypeSwitch();
  const usb = useUsbDeviceSwitch(
    useCallback(() => {
      const mode = requestedMode.current;
      if (requestedType.current) {
        setPointerType(requestedType.current, () => setMouseMode("absolute"));
      } else if (mode) setMouseMode(mode);
    }, [setMouseMode, setPointerType]),
  );
  const busy = usb.busy || settingType;
  const chooseMouseMode = (mode: MouseMode) => {
    requestedType.current = null;
    if (mice[mode]) {
      requestedMode.current = null;
      usb.dismiss();
      return setMouseMode(mode);
    }
    requestedMode.current = mode;
    usb.request({ [`${mode}_mouse`]: true });
  };

  const pointerModes = pointerType === null ? pointerModeOptions.slice(0, 2) : pointerModeOptions;
  const currentMode: PointerMode =
    mouseMode === "absolute" && (pointerType === "pen" || pointerType === "touch")
      ? pointerType
      : mouseMode;
  const choosePointerMode = (mode: PointerMode) => {
    if (mode === "relative") return chooseMouseMode(mode);
    const type = mode === "absolute" ? "mouse" : mode;
    if (pointerType === null || pointerType === type) return chooseMouseMode("absolute");
    if (mice.absolute) {
      usb.dismiss();
      return setPointerType(type, () => setMouseMode("absolute"));
    }
    requestedType.current = type;
    usb.request({ absolute_mouse: true });
  };

  const [selectedJigglerOption, setSelectedJigglerOption] = useState<JigglerValues | null>(null);
  const [currentJigglerConfig, setCurrentJigglerConfig] = useState<JigglerConfig | null>(null);

  const scrollThrottlingOptions = [
    { value: "0", label: m.mouse_scroll_off() },
    { value: "10", label: m.mouse_scroll_low() },
    { value: "25", label: m.mouse_scroll_medium() },
    { value: "50", label: m.mouse_scroll_high() },
    { value: "100", label: m.mouse_scroll_very_high() },
  ];

  const { send } = useJsonRpc();

  const syncJigglerSettings = useCallback(() => {
    send("getJigglerState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      const isEnabled = resp.result as boolean;
      console.log("Jiggler is enabled:", isEnabled);

      // If the jiggler is disabled, set the selected option to "disabled" and nothing else
      if (!isEnabled) return setSelectedJigglerOption("disabled");

      send("getJigglerConfig", {}, (resp: JsonRpcResponse) => {
        if ("error" in resp) return;
        const result = resp.result as JigglerConfig;
        setCurrentJigglerConfig(result);

        const value = jigglerOptions.find(
          o =>
            o?.config?.inactivity_limit_seconds === result.inactivity_limit_seconds &&
            o?.config?.jitter_percentage === result.jitter_percentage &&
            o?.config?.schedule_cron_tab === result.schedule_cron_tab,
        )?.value;

        setSelectedJigglerOption(value || "custom");
      });
    });
  }, [send]);

  useEffect(() => {
    syncJigglerSettings();
  }, [syncJigglerSettings]);

  const saveJigglerConfig = useCallback(
    (jigglerConfig: JigglerConfig) => {
      // We assume the jiggler should be set to enabled if the config is being updated
      send("setJigglerState", { enabled: true }, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          return notifications.error(
            m.mouse_jiggler_failed_state({ error: resp.error.data || m.unknown_error() }),
          );
        }
      });

      send("setJigglerConfig", { jigglerConfig }, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          const errorMsg = resp.error.data || m.unknown_error();

          // Check for cron syntax errors and provide user-friendly message
          if (
            errorMsg.includes("invalid syntax") ||
            errorMsg.includes("parse failure") ||
            errorMsg.includes("invalid cron")
          ) {
            return notifications.error(m.mouse_jiggler_invalid_cron());
          }

          return notifications.error(m.mouse_jiggler_error_config({ error: errorMsg }));
        }

        notifications.success(m.mouse_jiggler_config_updated());
        syncJigglerSettings();
      });
    },
    [send, syncJigglerSettings],
  );

  const handleJigglerChange = (option: JigglerValues) => {
    if (option === "custom") {
      setSelectedJigglerOption("custom");
      // We don't need to sync the jiggler settings when the option is "custom". The user will press "Save" to save the custom settings.
      return;
    }

    // We don't need to update the device jiggler state when the option is "disabled"
    if (option === "disabled") {
      send("setJigglerState", { enabled: false }, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          return notifications.error(
            m.mouse_jiggler_failed_state({ error: resp.error.data || m.unknown_error() }),
          );
        }
      });

      notifications.success(m.mouse_jiggler_config_updated());
      return setSelectedJigglerOption("disabled");
    }

    const jigglerConfig = jigglerOptions.find(o => o.value === option)?.config;
    if (!jigglerConfig) {
      return notifications.error(m.mouse_jiggler_error_config());
    }

    saveJigglerConfig(jigglerConfig);
  };

  return (
    <>
      <SettingsSection title={m.mouse_title()}>
        <SettingsItem
          title={m.mouse_hide_cursor_title()}
          description={m.mouse_hide_cursor_description()}
        >
          <Switch checked={isCursorHidden} onChange={e => setCursorVisibility(e.target.checked)} />
        </SettingsItem>

        <SettingsItem
          title={m.mouse_scroll_throttling_title()}
          description={m.mouse_scroll_throttling_description()}
        >
          <Select
            size="SM"
            className="max-w-[292px]"
            value={scrollThrottling.toString()}
            onChange={next => setScrollThrottling(parseInt(next))}
            options={scrollThrottlingOptions}
          />
        </SettingsItem>

        <SettingsItem
          title={m.mouse_scroll_invert_title()}
          description={m.mouse_scroll_invert_description()}
        >
          <Switch checked={invertScroll} onChange={e => setInvertScroll(e.target.checked)} />
        </SettingsItem>
      </SettingsSection>

      <SettingsSection>
        <SettingsItem title={m.mouse_jiggler_title()} description={m.mouse_jiggler_description()}>
          <Select
            size="SM"
            data-testid="jiggler-select"
            value={selectedJigglerOption || "disabled"}
            options={[
              ...jigglerOptions.map(option => ({
                value: option.value,
                label: option.label,
              })),
              { value: "custom", label: m.mouse_jiggler_custom() },
            ]}
            onChange={next => {
              handleJigglerChange(next as JigglerValues);
            }}
          />
        </SettingsItem>

        {selectedJigglerOption === "custom" && (
          <JigglerSetting
            onSave={saveJigglerConfig}
            defaultJigglerState={currentJigglerConfig || undefined}
          />
        )}
      </SettingsSection>

      <SettingsSection title={m.mouse_modes_title()}>
        {pointerModes.map(({ mode, title, description }) => (
          <SettingsItem key={mode} title={title} description={description}>
            <Radio
              name="mouse-mode"
              data-testid={`mouse-mode-${mode}`}
              checked={currentMode === mode}
              disabled={busy}
              onChange={() => choosePointerMode(mode)}
              onClick={() => currentMode === mode && choosePointerMode(mode)}
            />
          </SettingsItem>
        ))}
        {(currentMode === "pen" || currentMode === "touch") && (
          <SettingsItem title={m.mouse_area_title()} description={m.mouse_area_description()}>
            <Select
              size="SM"
              data-testid="pointer-area"
              aria-label={m.mouse_area_title()}
              value={pointerArea}
              onChange={next => setPointerArea(next as PointerArea)}
              options={[
                { value: "video", label: m.mouse_area_video() },
                { value: "picture", label: m.mouse_area_picture() },
              ]}
            />
          </SettingsItem>
        )}
        <UsbDeviceFixes usb={usb} />
      </SettingsSection>
    </>
  );
}
