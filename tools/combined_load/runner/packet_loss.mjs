import { sleep } from './driver.mjs';

export const DROP_MS = 100;
const RATE_OF_NO_LIMIT = 1e9;
export const NO_LOSS = { offline: false, latency: 0, downloadThroughput: RATE_OF_NO_LIMIT,
  uploadThroughput: RATE_OF_NO_LIMIT, packetLoss: 0 };
export const ALL_LOST = { ...NO_LOSS, packetLoss: 100 };

const NOTICED_WITHIN_MS = 500;

export function packetLossSwitch({ emulate, video, now = Date.now, wait = sleep }) {
  let attached = false;
  let lost = false;
  const count = (report, name, before) => Math.max(0, (report?.[name] ?? 0) - (before?.[name] ?? 0));
  return {
    prepare: async () => {
      await emulate(NO_LOSS);
      attached = true;
      return {};
    },
    on: async () => {
      const before = await video();
      if (!before) throw new Error('packetLoss needs the Mini\'s video in the page, and the page has none');
      const from = now();
      await emulate(ALL_LOST);
      lost = true;
      await wait(Math.max(0, DROP_MS - (now() - from)));
      await emulate(NO_LOSS);
      const endedAt = now();
      for (;;) {
        const report = await video();
        if (count(report, 'packetsLost', before) + count(report, 'nackCount', before) > 0) return;
        if (now() - endedAt >= NOTICED_WITHIN_MS) {
          throw new Error(`the page's connection lost no packet: the browser missed no video packet ${NOTICED_WITHIN_MS} ms after ` +
            `Chrome's network emulation was set to lose every packet for ${DROP_MS} ms` +
            (attached ? '' : '; the emulation was not set before the page loaded'));
        }
        await wait(25);
      }
    },
    off: async () => {
      lost = false;
      if (attached) await emulate(NO_LOSS);
    },
    isOn: () => lost,
  };
}
