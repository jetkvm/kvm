import type { MouseMode } from "./stores";
import type { MouseMotion } from "./useMouse";

// Let the first report through immediately. Bound the rate of subsequent
// movement reports so a high-polling-rate mouse cannot fill the HID queue.
const reportIntervalMs = 5;

export function listenForMouseMotion(
  video: HTMLVideoElement,
  send: (event: MouseEvent, sample?: MouseMotion) => void,
  signal: AbortSignal,
  rawMode: MouseMode | null,
) {
  if (!rawMode || !("onpointerrawupdate" in video)) {
    video.addEventListener("mousemove", send, { signal });
    return;
  }

  const locked = () => document.pointerLockElement === video;
  // Check the actual lock before each event. React may still be updating.
  const unlockedRelative = () => rawMode === "relative" && !locked();
  let raw: PointerEvent | undefined;
  let rawDeltas = false;
  let pending: { event: MouseEvent; sample: MouseMotion; locked: boolean } | undefined;
  let lastTime = -Infinity;
  let buttons = 0;
  let timer = 0;

  function reset() {
    clearTimeout(timer);
    timer = 0;
    pending = undefined;
    raw = undefined;
    rawDeltas = false;
    lastTime = -Infinity;
  }

  function flush() {
    clearTimeout(timer);
    timer = 0;
    const report = pending;
    pending = undefined;
    if (!report || report.locked !== locked()) return;
    lastTime = performance.now();
    send(report.event, report.sample);
  }

  function move(e: MouseEvent) {
    const relative = locked();
    const changed = buttons !== e.buttons;
    if (relative && !changed && !e.movementX && !e.movementY) return;
    if (changed && relative) flush();
    buttons = e.buttons;
    // Offsets can become document-relative after dispatch. Save the latest
    // position now. Under pointer lock every delta contributes to travel.
    const delta = relative && pending?.locked ? pending.sample : undefined;
    pending = {
      event: e,
      locked: relative,
      sample: {
        offsetX: relative ? 0 : e.offsetX,
        offsetY: relative ? 0 : e.offsetY,
        movementX: (delta?.movementX ?? 0) + e.movementX,
        movementY: (delta?.movementY ?? 0) + e.movementY,
        buttons,
      },
    };
    const remaining = lastTime + reportIntervalMs - performance.now();
    if (remaining <= 0 || changed) flush();
    else if (!timer) timer = window.setTimeout(flush, Math.ceil(remaining));
  }

  const options = { signal, passive: true };
  video.addEventListener(
    "pointerrawupdate",
    e => {
      if (!(e instanceof PointerEvent) || e.pointerType !== "mouse" || unlockedRelative()) return;
      // A raw report can have zero movement even when mousemove carries
      // the full distance. Switch only after receiving a usable delta.
      if (!locked()) raw = e;
      else if (e.movementX || e.movementY) rawDeltas = true;
      move(e);
    },
    options,
  );
  video.addEventListener(
    "pointermove",
    e => {
      if (unlockedRelative()) return;
      if (e.pointerType !== "mouse") {
        if (e.pointerType === "pen" && e.isPrimary && !locked()) {
          reset();
          send(e);
        }
        return;
      }
      // A second button can change without a pointerdown or pointerup.
      if (locked()) {
        if (e.buttons !== buttons) move(e);
        return;
      }
      const previous = raw;
      raw = undefined;
      if (
        previous &&
        previous.clientX === e.clientX &&
        previous.clientY === e.clientY &&
        previous.buttons === e.buttons
      )
        return;
      move(e);
    },
    options,
  );
  // Some browsers deliver only mousemove under pointer lock. Once raw
  // events arrive, mousemove repeats the same distance.
  video.addEventListener(
    "mousemove",
    e => {
      if (unlockedRelative()) send(e);
      else if (locked() && !rawDeltas) move(e);
    },
    options,
  );

  // Clicks carry the latest absolute position. For pointer lock, send
  // outstanding movement with the old buttons before the click.
  const click = (e: PointerEvent) => {
    if (locked()) flush();
    else reset();
    buttons = e.buttons;
  };
  video.addEventListener("pointerdown", click, options);
  video.addEventListener("pointerup", click, options);
  video.addEventListener("wheel", flush, options);
  video.addEventListener("pointercancel", reset, options);
  window.addEventListener("blur", reset, options);
  document.addEventListener("visibilitychange", reset, options);
  document.addEventListener("pointerlockchange", reset, options);
  signal.addEventListener("abort", reset, { once: true });
}
