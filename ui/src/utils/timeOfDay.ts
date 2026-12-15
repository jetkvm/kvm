export interface TimeChoice {
  value: string;
  label: string;
}

export const TIME_STEP_MINUTES = 30;

const pad = (n: number) => String(n).padStart(2, "0");

export function timeValue(minutes: number): string {
  return `${pad(Math.floor(minutes / 60))}:${pad(minutes % 60)}`;
}

export function minutesOf(value: string): number {
  const [hours, minutes] = value.split(":").map(Number);
  return hours * 60 + minutes;
}

export function timeFormat(locale?: string) {
  const twelveHour =
    new Intl.DateTimeFormat(locale, { hour: "numeric" }).resolvedOptions().hour12 === true;
  const formatter = new Intl.DateTimeFormat(locale, {
    hour: twelveHour ? "numeric" : "2-digit",
    minute: "2-digit",
    hour12: twelveHour,
  });
  const format = (value: string) => {
    const minutes = minutesOf(value);
    return formatter.format(new Date(2000, 0, 1, Math.floor(minutes / 60), minutes % 60));
  };
  return { format, twelveHour };
}

const compact = (text: string) => text.toLowerCase().replace(/[\s  .]/g, "");

export function parseTime(text: string, twelveHour: boolean): string[] {
  const match = /^(\d{1,2})(?::?(\d{2}))?(am?|pm?)?$/.exec(compact(text));
  if (!match) return [];
  const hours = Number(match[1]);
  const minutes = Number(match[2] ?? 0);
  const meridiem = match[3]?.[0];
  if (minutes > 59) return [];
  if (meridiem) {
    if (hours < 1 || hours > 12) return [];
    return [timeValue(((hours % 12) + (meridiem === "p" ? 12 : 0)) * 60 + minutes)];
  }
  if (hours > 23) return [];
  if (twelveHour && hours >= 1 && hours <= 12) {
    const morning = (hours % 12) * 60 + minutes;
    const first = hours === 12 ? morning + 12 * 60 : morning;
    const second = hours === 12 ? morning : morning + 12 * 60;
    return [timeValue(first), timeValue(second)];
  }
  return [timeValue(hours * 60 + minutes)];
}

export function timeChoices(
  query: string,
  value: string,
  format: (value: string) => string,
  twelveHour: boolean,
): TimeChoice[] {
  const grid: string[] = [];
  for (let minutes = 0; minutes < 24 * 60; minutes += TIME_STEP_MINUTES) {
    grid.push(timeValue(minutes));
  }
  const typed = compact(query);
  let values: string[];
  if (typed === "") {
    values = grid.includes(value) ? grid : [...grid, value].sort();
  } else {
    const starts = grid.filter(time => {
      const label = compact(format(time));
      return label.startsWith(typed) || label.replace(/^0/, "").startsWith(typed);
    });
    values = [...new Set([...parseTime(query, twelveHour), ...starts])];
  }
  return values.map(time => ({ value: time, label: format(time) }));
}
