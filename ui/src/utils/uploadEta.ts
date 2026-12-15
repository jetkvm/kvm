export type RateSample = { time: number; bytes: number };

export const RATE_WINDOW_MS = 10_000;
export const RATE_MIN_SPAN_MS = 3_000;
export const MAX_REMAINING_S = 24 * 60 * 60;

export function addRateSample(samples: RateSample[], time: number, bytes: number): void {
  samples.push({ time, bytes });
  const windowStart = time - RATE_WINDOW_MS;
  while (samples.length > 2 && samples[1].time <= windowStart) samples.shift();
}

export function uploadRate(samples: RateSample[], now: number): number | null {
  if (samples.length === 0 || now - samples[0].time < RATE_MIN_SPAN_MS) return null;
  const windowStart = now - RATE_WINDOW_MS;
  let anchor = samples[0];
  for (const sample of samples) {
    if (sample.time > windowStart) break;
    anchor = sample;
  }
  const last = samples[samples.length - 1];
  return Math.max(0, last.bytes - anchor.bytes) / ((now - anchor.time) / 1000);
}

export function remainingSeconds(rate: number | null, bytesLeft: number): number | null {
  if (rate === null || rate <= 0 || bytesLeft <= 0) return null;
  const seconds = bytesLeft / rate;
  return seconds > MAX_REMAINING_S ? null : seconds;
}

export type RemainingTime =
  | { unit: "s"; seconds: number }
  | { unit: "min"; minutes: number }
  | { unit: "h"; hours: number; minutes: number };

export function remainingTime(seconds: number): RemainingTime {
  const fiveSeconds = Math.max(5, Math.ceil(seconds / 5) * 5);
  if (fiveSeconds < 60) return { unit: "s", seconds: fiveSeconds };
  const minutes = Math.max(1, Math.round(seconds / 60));
  if (minutes < 60) return { unit: "min", minutes };
  return { unit: "h", hours: Math.floor(minutes / 60), minutes: minutes % 60 };
}
