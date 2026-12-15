import { useEffect, useMemo, useRef, useState } from "react";

import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import InputField from "@components/InputField";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import Switch from "@components/Switch";
import notifications from "@/notifications";
import {
  DisplaySchedule,
  DisplayWindow,
  DisplayWindowName,
  isTimeOfDay,
  scheduleWithWindow,
  settingWriter,
} from "@/utils/displaySchedule";
import { m } from "@localizations/messages.js";

export interface DisplayScheduleState {
  schedule: DisplaySchedule | null;
  timezones: string[];
  store: (next: DisplaySchedule) => void;
}

export function useDisplaySchedule(): DisplayScheduleState {
  const { send } = useJsonRpc();
  const [schedule, setSchedule] = useState<DisplaySchedule | null>(null);
  const [timezones, setTimezones] = useState<string[]>([]);

  const sendNow = useRef(send);
  useEffect(() => {
    sendNow.current = send;
  }, [send]);
  const [writer] = useState(() =>
    settingWriter<DisplaySchedule>({
      send: value =>
        new Promise(resolve => {
          void sendNow
            .current("setDisplaySchedule", { params: value }, (resp: JsonRpcResponse) =>
              resolve("error" in resp ? resp.error.data || m.unknown_error() : null),
            )
            .then(sent => {
              if (!sent) resolve(m.unknown_error());
            });
        }),
      show: setSchedule,
      succeeded: () => notifications.success(m.hardware_display_schedule_success()),
      failed: error => notifications.error(m.hardware_display_schedule_error({ error })),
    }),
  );

  useEffect(() => {
    writer.reset();
    send("getTimezones", {}, (zones: JsonRpcResponse) => {
      if ("error" in zones) console.error("Failed to get time zones:", zones.error);
      else setTimezones(zones.result as string[]);
      const found = writer.read();
      send("getDisplaySchedule", {}, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          console.error("Failed to get display schedule:", resp.error);
          return;
        }
        found(resp.result as DisplaySchedule);
      });
    });
  }, [send, writer]);

  return { schedule, timezones, store: writer.write };
}

function TimeField({
  label,
  value,
  disabled,
  onStore,
}: {
  label: string;
  value: string;
  disabled: boolean;
  onStore: (value: string) => void;
}) {
  const [typed, setTyped] = useState(value);
  const [shown, setShown] = useState(value);
  if (shown !== value) {
    setShown(value);
    setTyped(value);
  }
  return (
    <InputField
      size="SM"
      type="time"
      className="dark:[color-scheme:dark]"
      aria-label={label}
      disabled={disabled}
      value={typed}
      onChange={e => setTyped(e.target.value)}
      onBlur={e => {
        if (e.target.value === value) return;
        if (isTimeOfDay(e.target.value)) onStore(e.target.value);
        else setTyped(value);
      }}
    />
  );
}

export function DisplayWindowSetting({
  name,
  title,
  state,
}: {
  name: DisplayWindowName;
  title: string;
  state: DisplayScheduleState;
}) {
  const { schedule, timezones, store } = state;
  if (!schedule) return null;
  const window = schedule[name];
  const change = (next: Partial<DisplayWindow>) =>
    store(
      scheduleWithWindow(
        schedule,
        name,
        next,
        timezones,
        Intl.DateTimeFormat().resolvedOptions().timeZone,
      ),
    );

  return (
    <SettingsItem title={title}>
      <div className="flex items-center gap-x-3">
        <div className="flex items-center gap-x-2">
          <TimeField
            label={m.hardware_display_schedule_start_title()}
            value={window.start}
            disabled={!window.enabled}
            onStore={start => change({ start })}
          />
          <span className="text-sm text-ink-muted">–</span>
          <TimeField
            label={m.hardware_display_schedule_end_title()}
            value={window.end}
            disabled={!window.enabled}
            onStore={end => change({ end })}
          />
        </div>
        <Switch
          aria-label={title}
          data-testid={`display-${name}-window`}
          checked={window.enabled}
          onChange={e => change({ enabled: e.target.checked })}
        />
      </div>
    </SettingsItem>
  );
}

export function DisplayScheduleTimezone({ state }: { state: DisplayScheduleState }) {
  const { schedule, timezones, store } = state;
  const options = useMemo(
    () => timezones.map(timezone => ({ value: timezone, label: timezone })),
    [timezones],
  );
  if (!schedule || !(schedule.dim.enabled || schedule.off.enabled)) return null;

  return (
    <SettingsItem title={m.hardware_display_schedule_timezone_title()}>
      <Select
        size="SM"
        value={schedule.timezone}
        data-testid="display-schedule-timezone"
        options={
          options.length ? options : [{ value: schedule.timezone, label: schedule.timezone }]
        }
        onChange={timezone => store({ ...schedule, timezone })}
      />
    </SettingsItem>
  );
}
