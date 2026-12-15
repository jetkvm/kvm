import { useEffect, useId, useMemo, useRef, useState } from "react";
import { LuX } from "react-icons/lu";

import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { Button } from "@components/Button";
import InputField from "@components/InputField";
import { SelectMenuBasic } from "@components/SelectMenuBasic";
import { SettingsItem } from "@components/SettingsItem";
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

export function DisplayRuleGroup({
  title,
  children,
}: {
  title: string;
  children: React.ReactNode;
}) {
  return (
    <div className="space-y-3">
      <div className="text-base font-semibold text-black dark:text-white">{title}</div>
      <div className="space-y-3 pl-4">{children}</div>
    </div>
  );
}

function TimeField({
  label,
  value,
  onStore,
}: {
  label: string;
  value: string;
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
  description,
  state,
}: {
  name: DisplayWindowName;
  description: string;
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
    <SettingsItem
      size="SM"
      title={m.hardware_display_schedule_between_title()}
      description={description}
    >
      {window.enabled ? (
        <div className="flex items-center gap-x-2">
          <TimeField
            label={m.hardware_display_schedule_start_title()}
            value={window.start}
            onStore={start => change({ start })}
          />
          <span className="text-sm text-slate-700 dark:text-slate-300">–</span>
          <TimeField
            label={m.hardware_display_schedule_end_title()}
            value={window.end}
            onStore={end => change({ end })}
          />
          <Button
            size="SM"
            theme="light"
            type="button"
            aria-label={m.hardware_time_never()}
            LeadingIcon={LuX}
            onClick={() => change({ enabled: false })}
          />
        </div>
      ) : (
        <SelectMenuBasic
          size="SM"
          label=""
          value="never"
          options={[
            { value: "never", label: m.hardware_time_never() },
            { value: "set", label: m.hardware_display_schedule_set_times() },
          ]}
          onChange={e => {
            if (e.target.value === "set") change({ enabled: true });
          }}
        />
      )}
    </SettingsItem>
  );
}

export function DisplayScheduleTimezone({ state }: { state: DisplayScheduleState }) {
  const { schedule, timezones, store } = state;
  const options = useMemo(
    () => timezones.map(timezone => ({ value: timezone, label: timezone })),
    [timezones],
  );
  const id = useId();
  if (!schedule || !(schedule.dim.enabled || schedule.off.enabled)) return null;
  const [before, after] = m.hardware_display_schedule_timezone({ timezone: "\n" }).split("\n");

  return (
    <div className="flex items-center gap-x-2 text-xs text-slate-600 dark:text-slate-400">
      {before && <label htmlFor={id}>{before.trim()}</label>}
      <SelectMenuBasic
        size="XS"
        id={id}
        label=""
        value={schedule.timezone}
        options={
          options.length ? options : [{ value: schedule.timezone, label: schedule.timezone }]
        }
        onChange={e => store({ ...schedule, timezone: e.target.value })}
      />
      {after && <label htmlFor={id}>{after.trim()}</label>}
    </div>
  );
}
