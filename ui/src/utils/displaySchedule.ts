export interface DisplayWindow {
  enabled: boolean;
  start: string;
  end: string;
}

export interface DisplaySchedule {
  dim: DisplayWindow;
  off: DisplayWindow;
  timezone: string;
}

export type DisplayWindowName = "dim" | "off";

const TIME = /^([01]\d|2[0-3]):[0-5]\d$/;

export function isTimeOfDay(value: string): boolean {
  return TIME.test(value);
}

export function scheduleWithWindow(
  schedule: DisplaySchedule,
  name: DisplayWindowName,
  change: Partial<DisplayWindow>,
  timezones: readonly string[],
  browserTimezone: string,
): DisplaySchedule {
  const next = { ...schedule, [name]: { ...schedule[name], ...change } };
  if (next.timezone || !(next.dim.enabled || next.off.enabled)) return next;
  return { ...next, timezone: timezones.includes(browserTimezone) ? browserTimezone : "UTC" };
}

export interface SettingWriterIo<T> {
  send: (value: T) => Promise<string | null>;
  show: (value: T) => void;
  succeeded: () => void;
  failed: (error: string) => void;
}

export interface SettingWriter<T> {
  read: () => (value: T) => void;
  write: (value: T) => void;
  reset: () => void;
}

export function settingWriter<T>(io: SettingWriterIo<T>): SettingWriter<T> {
  let stored: T | undefined;
  let wanted: T | undefined;
  let writing = false;
  let channel = 0;
  let writes = 0;

  const next = () => {
    if (wanted === undefined) return;
    const value = wanted;
    const sentOn = channel;
    writing = true;
    void io.send(value).then(error => {
      if (sentOn !== channel) return;
      writing = false;
      if (error === null) {
        stored = value;
        writes++;
      } else io.failed(error);
      if (wanted !== value) {
        next();
        return;
      }
      wanted = undefined;
      if (error === null) io.succeeded();
      else if (stored !== undefined) io.show(stored);
    });
  };

  return {
    read: () => {
      const askedOn = channel;
      const askedAfter = writes;
      return value => {
        if (askedOn !== channel || askedAfter !== writes) return;
        stored = value;
        if (wanted === undefined) io.show(value);
      };
    },
    write: value => {
      wanted = value;
      io.show(value);
      if (!writing) next();
    },
    reset: () => {
      channel++;
      writing = false;
      wanted = undefined;
    },
  };
}
