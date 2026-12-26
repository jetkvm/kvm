import { isLinuxDesktop } from "@/utils";

const measuredFrames = 8;
const measureTimeoutMs = 400;
const slowScreenHz = 70;

/** The refresh rate of the screen that shows the page. Undefined for a hidden page. */
function measureScreenHz(): Promise<number | undefined> {
  return new Promise(resolve => {
    const times: number[] = [];
    let frame = requestAnimationFrame(function tick(now) {
      times.push(now);
      if (times.length <= measuredFrames) {
        frame = requestAnimationFrame(tick);
        return;
      }
      // A busy page skips refreshes, so the median interval is the screen's.
      const intervals = times.slice(1).map((time, index) => time - times[index]);
      intervals.sort((a, b) => a - b);
      resolve(1000 / intervals[measuredFrames / 2]);
    });
    setTimeout(() => {
      cancelAnimationFrame(frame);
      resolve(undefined);
    }, measureTimeoutMs);
  });
}

/**
 * The maximum playout delay to ask the device for. With 0, Chrome gives each
 * frame to the compositor as it arrives, which is the fastest. On Wayland,
 * Chrome then keeps a queue of about four frames for a 60 Hz screen (69 ms to
 * the screen). With 10 ms, Chrome selects the newest frame at each refresh, and
 * no queue builds up (23 ms). A faster screen drains the queue.
 */
export async function measurePlayoutMaxMs(): Promise<number> {
  if (!isLinuxDesktop()) return 0;
  const hz = await measureScreenHz();
  return hz !== undefined && hz >= slowScreenHz ? 0 : 10;
}
