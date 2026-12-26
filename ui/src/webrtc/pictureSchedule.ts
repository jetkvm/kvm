const measuredRefreshes = 60;
const minPeriodMs = 8;
const maxPeriodMs = 50;
const maxGroupedPeriodMs = 8.5;

const deadline = 0.75;
const lateDeadline = 0.15;
const fastRefreshMs = 10;
const slowestMacRefreshMs = 1000 / 60;
const phaseBeforeDeadline = 0.42;
const phaseTolerance = 0.02;
const settledPhase = 0.1;
const settledGain = 0.4;
const minPictures = 6;
const settledStepMs = 500;
const searchStepMs = 200;

const picturesPerSkip = 24;
const picturesUntilSkipShows = 6;
const maxSkips = 4;
const picturesQueuedAtStart = 4;
const maxPicturesInARow = 60;

const refreshTolerance = 0.2;
const maxStrayTicks = 4;
const driftTolerance = 0.05;
const driftGain = 1 / 16;

export type Platform = "mac" | "windows" | "other";

const fraction = (value: number) => value - Math.floor(value);
const nearestZero = (value: number) => value - Math.round(value);

function median(values: number[]) {
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[sorted.length >> 1];
}

/**
 * The capture times that make each picture arrive in time for the same refresh
 * of the screen. Chrome draws at a deadline, a part of the picture period after
 * the refresh. Two pictures between two deadlines start a queue in the
 * compositor, and only a refresh without a picture drains it. So this class
 * also skips a picture when a queue starts.
 *
 * All times are in the time base of performance.now(), in ms. A returned shift
 * is in µs, for setVideoSchedule.
 */
export class PictureSchedule {
  readonly #refreshesPerPicture: number;
  readonly #firstTick: number;
  readonly #platform: Platform;
  readonly #deadline: number;
  #refreshMs: number;
  #base: number;
  #strayTicks = 0;
  #drift = 0;

  #phases: number[] = [];
  #settled = false;
  #stepAt: number;

  #window: number | undefined;
  #queued = picturesQueuedAtStart;
  #lastGap: number;
  #skipAfter = 0;
  #skips = maxSkips;
  #skipsAt: number;

  private constructor(
    ticks: number[],
    refreshMs: number,
    refreshesPerPicture: number,
    platform: Platform,
  ) {
    const now = ticks[ticks.length - 1];
    const late = platform === "mac" || (platform === "windows" && refreshMs < fastRefreshMs);
    this.#platform = platform;
    this.#deadline = (late ? lateDeadline : deadline) / refreshesPerPicture;
    this.#refreshesPerPicture = refreshesPerPicture;
    this.#firstTick = ticks[0];
    this.#refreshMs = refreshMs;
    this.#base = now;
    this.#stepAt = now + searchStepMs;
    this.#lastGap = now;
    this.#skipsAt = now;
  }

  /** Undefined for a screen whose refresh rate is no multiple of a picture rate up to 120. */
  static fromTicks(ticks: number[], platform: Platform): PictureSchedule | undefined {
    const typical = median(ticks.slice(1).map((tick, index) => tick - ticks[index]));
    let refreshes = 0;
    for (let i = 1; i < ticks.length; i++) {
      refreshes += Math.round((ticks[i] - ticks[i - 1]) / typical);
    }
    let refreshMs = (ticks[ticks.length - 1] - ticks[0]) / refreshes;
    if (platform === "mac") refreshMs /= Math.max(1, Math.round(refreshMs / slowestMacRefreshMs));
    const perPicture = Math.ceil(minPeriodMs / refreshMs);
    const periodMs = perPicture * refreshMs;
    if (!(periodMs <= (perPicture === 1 ? maxPeriodMs : maxGroupedPeriodMs))) return undefined;
    return new PictureSchedule(ticks, refreshMs, perPicture, platform);
  }

  get #periodMs() {
    return this.#refreshMs * this.#refreshesPerPicture;
  }

  get periodUs() {
    return Math.round(this.#periodMs * 1000);
  }

  /**
   * Takes two refreshes in a row. False when they no longer fit, as on another
   * screen. On a Mac, Chrome slows the refresh of the page to 30 Hz and 15 Hz
   * when no input comes, but not the video.
   */
  tick(previous: number, time: number): boolean {
    const distance = (time - previous) / this.#refreshMs;
    const slowed =
      this.#platform === "mac" && time - previous > slowestMacRefreshMs * (1 + refreshTolerance);
    const expected = slowed ? Math.max(1, Math.round(distance)) : 1;
    const stray = Math.abs(distance - expected) > refreshTolerance;
    this.#strayTicks = stray ? this.#strayTicks + 1 : 0;
    if (stray) return this.#strayTicks < maxStrayTicks;
    this.#drift += (distance - expected - this.#drift) * driftGain;
    if (Math.abs(this.#drift) > driftTolerance) return false;

    const total = Math.round((time - this.#firstTick) / this.#refreshMs);
    const passed = Math.round((time - this.#base) / this.#refreshMs);
    const offset = (time - this.#base) / this.#refreshMs - passed;
    const pictures = Math.floor(passed / this.#refreshesPerPicture);
    this.#base += pictures * this.#periodMs + (offset * this.#refreshMs) / 2;
    if (this.#window !== undefined) this.#window -= pictures;
    if (total > measuredRefreshes) {
      this.#refreshMs += ((time - this.#firstTick) / total - this.#refreshMs) / 2;
    }
    return true;
  }

  /** Takes the arrival of a picture. Returns a shift when the sender must skip one. */
  picture(arrival: number): number | undefined {
    const position = (arrival - this.#base) / this.#periodMs;
    this.#phases.push(fraction(position));

    const window = Math.floor(position + 1 - this.#deadline);
    const empty = this.#window === undefined ? 1 : window - this.#window - 1;
    this.#window = window;
    if (empty > 0) this.#lastGap = arrival;
    this.#queued = Math.max(0, this.#queued - empty);

    const skipIntervalMs = picturesPerSkip * this.#periodMs;
    const refill = Math.floor((arrival - this.#skipsAt) / skipIntervalMs);
    if (refill > 0) {
      this.#skips = Math.min(maxSkips, this.#skips + refill);
      this.#skipsAt += refill * skipIntervalMs;
    }
    const queued = this.#queued > 0 || arrival - this.#lastGap > maxPicturesInARow * this.#periodMs;
    if (!queued || !this.#settled || this.#skips === 0 || arrival < this.#skipAfter) {
      return undefined;
    }
    this.#skips--;
    this.#skipAfter = arrival + picturesUntilSkipShows * this.#periodMs;
    return this.periodUs;
  }

  stepDue(now: number) {
    return now >= this.#stepAt;
  }

  /** Returns the shift that moves the arrivals to their place before the deadline. */
  step(now: number): number | undefined {
    const phases = this.#phases;
    let shift: number | undefined;
    if (phases.length >= minPictures) {
      this.#phases = [];
      const target = this.#deadline - phaseBeforeDeadline;
      const error = median(phases.map(phase => nearestZero(target - phase)));
      this.#settled = Math.abs(error) < settledPhase;
      if (Math.abs(error) > phaseTolerance) {
        shift = Math.round(error * (this.#settled ? settledGain : 1) * this.periodUs);
      }
    }
    this.#stepAt = now + (this.#settled ? settledStepMs : searchStepMs);
    return shift;
  }
}

const nextTick = () => new Promise<number>(resolve => requestAnimationFrame(resolve));
const pause = (ms: number) => new Promise(resolve => setTimeout(resolve, ms));

async function measureTicks(signal: AbortSignal): Promise<number[]> {
  const ticks: number[] = [];
  while (ticks.length <= measuredRefreshes && !signal.aborted) ticks.push(await nextTick());
  return ticks;
}

const pollMs = 4;
const otherScreenMs = 5000;

/** Keeps the schedule until signal aborts. Runs only while the page is visible. */
export async function keepPictureSchedule(
  receiver: RTCRtpReceiver,
  steer: (periodUs: number, shiftUs: number) => void,
  signal: AbortSignal,
  platform: Platform,
): Promise<void> {
  let steered = false;
  while (!signal.aborted) {
    const schedule = PictureSchedule.fromTicks(await measureTicks(signal), platform);
    if (signal.aborted) return;
    if (!schedule) {
      if (steered) steer(0, 0);
      steered = false;
      await pause(otherScreenMs);
      continue;
    }
    steered = true;
    steer(schedule.periodUs, 0);

    let lastPicture: number | undefined;
    let fits = true;
    let measuring = false;
    const measure = async () => {
      measuring = true;
      fits = schedule.tick(await nextTick(), await nextTick());
      measuring = false;
      const shift = schedule.step(performance.now());
      if (shift !== undefined && !signal.aborted) steer(schedule.periodUs, shift);
    };
    while (fits) {
      await pause(pollMs);
      if (signal.aborted) return;
      const picture = receiver.getSynchronizationSources()[0]?.timestamp;
      if (picture !== undefined && picture !== lastPicture) {
        lastPicture = picture;
        const shift = schedule.picture(
          picture > performance.timeOrigin ? picture - performance.timeOrigin : picture,
        );
        if (shift !== undefined) steer(schedule.periodUs, shift);
      }
      if (!measuring && schedule.stepDue(performance.now())) void measure();
    }
  }
}
