// Helpers for pasting into the target. Free of React and of the device
// connection, so the unit checks load them on their own.

export interface PasteQueue {
  // Runs the paste once the ones queued before it have finished. Resolves
  // true when it ran, false when a cancel dropped it before or while it ran.
  run(paste: () => Promise<void>): Promise<boolean>;
  // Drops every paste not yet finished; stopping the one the device is
  // typing is up to the caller.
  cancel(): void;
}

// A new paste on the device replaces one that is still typing, which cut off
// text that arrived in pieces, so each paste waits for the one before it.
export function createPasteQueue(): PasteQueue {
  let tail: Promise<unknown> = Promise.resolve();
  let generation = 0;
  return {
    run(paste) {
      const queued = generation;
      const result = tail.then(async () => {
        if (queued !== generation) return false;
        try {
          await paste();
          // The device also reports a paste it stopped on a cancel as ended.
          return queued === generation;
        } catch (error) {
          // A paste stopped by a cancel did not fail.
          if (queued !== generation) return false;
          throw error;
        }
      });
      tail = result.catch(() => undefined);
      return result;
    },
    cancel() {
      generation++;
      // A paste whose end never comes back must not hold up the next one.
      tail = Promise.resolve();
    },
  };
}
