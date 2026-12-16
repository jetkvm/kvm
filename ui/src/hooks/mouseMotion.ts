import type { MouseMode } from "./stores";
import type { MouseMotion } from "./useMouse";

// Let the first report through immediately. Bound the rate of subsequent
// movement reports so a high-polling-rate mouse cannot fill the HID queue.
const reportIntervalMs = 5;

export function listenForMouseMotion(
  video: HTMLVideoElement,
  send: (event: MouseEvent, sample?: MouseMotion, locked?: boolean) => void,
  signal: AbortSignal,
  rawMode: MouseMode | null,
) {
  if (!rawMode || !("onpointerrawupdate" in video)) {
    video.addEventListener("mousemove", send, { signal });
    return;
  }

  let locked = document.pointerLockElement === video;
  let raw: PointerEvent | undefined;
  let rawDeltas = false;
  let pending: { event: MouseEvent; sample: MouseMotion } | undefined;
  let lastTime = -Infinity;
  let buttons = 0;
  let timer = 0;

  function clearPending() {
    clearTimeout(timer);
    timer = 0;
    pending = undefined;
  }

  // Pen and touch can supersede an absolute mouse position, including
  // from a VideoTouch hold timer. Keep the mouse buttons and the raw
  // event so its matching pointermove cannot undo the newer position.
  function cancelPosition() {
    if (!locked) clearPending();
  }

  function reset() {
    clearPending();
    raw = undefined;
    rawDeltas = false;
    lastTime = -Infinity;
  }

  // The actual lock can change before pointerlockchange arrives. Reset
  // once per transition so a late notification keeps the new movement.
  function syncLock() {
    const current = document.pointerLockElement === video;
    if (locked !== current) {
      if (locked) sendPending();
      locked = current;
      reset();
    }
  }

  function sendPending() {
    if (!pending) return;
    const { event, sample } = pending;
    clearPending();
    lastTime = performance.now();
    send(event, sample, locked);
  }

  function flush() {
    syncLock();
    sendPending();
  }

  function move(e: MouseEvent, dx = e.movementX, dy = e.movementY) {
    const changed = buttons !== e.buttons;
    if (locked && !changed && !dx && !dy) return;
    if (changed && locked) flush();
    buttons = e.buttons;
    // Offsets can become document-relative after dispatch. Save the latest
    // position now. Under pointer lock every delta contributes to travel.
    const delta = locked ? pending?.sample : undefined;
    pending = {
      event: e,
      sample: {
        offsetX: locked ? 0 : e.offsetX,
        offsetY: locked ? 0 : e.offsetY,
        movementX: (delta?.movementX ?? 0) + dx,
        movementY: (delta?.movementY ?? 0) + dy,
        buttons,
      },
    };
    const remaining = lastTime + reportIntervalMs - performance.now();
    if (remaining <= 0 || changed) flush();
    else if (!timer) timer = window.setTimeout(flush, Math.ceil(remaining));
  }

  function motion(e: Event) {
    if (!(e instanceof MouseEvent)) return;
    syncLock();
    if (e.type === "mousemove") {
      if (!locked && rawMode === "relative") send(e);
      else if (locked && !rawDeltas) move(e);
      return;
    }
    if (!(e instanceof PointerEvent) || (!locked && rawMode === "relative")) return;
    if (e.pointerType !== "mouse") {
      cancelPosition();
      if (!locked && e.type === "pointermove" && e.pointerType === "pen" && e.isPrimary) send(e);
      return;
    }
    if (e.type === "pointerrawupdate") {
      // Some browsers report zero raw movement. Only suppress mousemove
      // after receiving a usable delta in this lock.
      if (!locked) raw = e;
      else if (e.movementX || e.movementY) rawDeltas = true;
      move(e);
      return;
    }

    // A second button can change through pointermove alone. Under lock,
    // movement comes from raw reports or mousemove, never both.
    if (locked) {
      if (e.buttons !== buttons) move(e, 0, 0);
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
  }

  // Clicks carry the latest absolute position. For pointer lock, send
  // outstanding movement with the old buttons before the click.
  const button = (e: PointerEvent) => {
    syncLock();
    if (e.pointerType !== "mouse") return cancelPosition();
    if (e.type === "pointercancel") return reset();
    if (locked) flush();
    else reset();
    buttons = e.buttons;
  };
  const options = { signal, passive: true };
  video.addEventListener("pointerrawupdate", motion, options);
  video.addEventListener("pointermove", motion, options);
  video.addEventListener("mousemove", motion, options);
  video.addEventListener("pointerdown", button, options);
  video.addEventListener("pointerup", button, options);
  video.addEventListener("pointercancel", button, options);
  video.addEventListener("wheel", flush, options);
  window.addEventListener("blur", reset, options);
  document.addEventListener("visibilitychange", reset, options);
  // Finish the drag in its original mode before WebRTCVideo releases the
  // buttons in its non-capturing listener.
  document.addEventListener("pointerlockchange", syncLock, { signal, capture: true });
  signal.addEventListener("abort", reset, { once: true });

  return cancelPosition;
}
