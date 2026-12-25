export type TimeAgoPart = { value: number; unit: Intl.RelativeTimeFormatUnit };

// Note, do not translate the unit names in DIVISIONS, as they must match Intl.RelativeTimeFormatUnit
const DIVISIONS: { amount: number; name: Intl.RelativeTimeFormatUnit }[] = [
  { amount: 60, name: "seconds" },
  { amount: 60, name: "minutes" },
  { amount: 24, name: "hours" },
  { amount: 7, name: "days" },
  { amount: 4.34524, name: "weeks" },
  { amount: 12, name: "months" },
  { amount: Number.POSITIVE_INFINITY, name: "years" },
];

export function timeAgoPart(seconds: number): TimeAgoPart | undefined {
  let duration = seconds;
  for (const [i, division] of DIVISIONS.entries()) {
    if (Math.abs(duration) < division.amount) {
      // 59.6 minutes rounds to 60, which reads as "1 hour ago", not "60 minutes ago"
      const value = Math.round(duration);
      const next = DIVISIONS[i + 1];
      if (next && Math.round(Math.abs(duration)) >= division.amount) {
        return { value: Math.round(duration / division.amount), unit: next.name };
      }
      return { value, unit: division.name };
    }
    duration /= division.amount;
  }
}
