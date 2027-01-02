import type { MouseMode } from "./stores";
import type { MouseMotion } from "./useMouse";

// Let the first report through immediately. Bound the rate of subsequent
// movement reports so a high-polling-rate mouse cannot fill the HID queue.
const reportIntervalMs = 5;

interface MotionOptions {
  signal: AbortSignal;
  mode: MouseMode;
  localControl: boolean;
}

const buttonBits = [1, 4, 2, 8, 16];

export function listenForMouseMotion(
  video: HTMLVideoElement,
  send: (event: MouseEvent, sample?: MouseMotion, locked?: boolean) => void,
  { signal, mode, localControl }: MotionOptions,
) {
  // On macOS, Firefox and Safari read `buttons` from the state of the hardware,
  // which misses a click that mouse software makes. `button` has it.
  let missed = 0;
  const pressed = (e: MouseEvent) => e.buttons | missed;
  const trackMissed = (e: PointerEvent) => {
    const bit = buttonBits[e.button] ?? 0;
    missed = e.type === "pointerdown" ? missed | (bit & ~e.buttons) : missed & ~bit;
  };
  const clearMissed = () => {
    missed = 0;
  };
  const sendMouse = (e: MouseEvent) =>
    send(e, {
      offsetX: e.offsetX,
      offsetY: e.offsetY,
      movementX: e.movementX,
      movementY: e.movementY,
      buttons: pressed(e),
    });
  video.addEventListener("pointerdown", trackMissed, { signal });
  // The release can be outside the video. While another button is down, it is
  // a pointermove.
  window.addEventListener("pointerup", trackMissed, { signal, capture: true });
  window.addEventListener("pointermove", trackMissed, { signal, capture: true });
  window.addEventListener("pointercancel", clearMissed, { signal, capture: true });
  window.addEventListener("blur", clearMissed, { signal });
  if (!localControl || !("onpointerrawupdate" in video)) {
    video.addEventListener("mousemove", sendMouse, { signal });
    video.addEventListener("pointerdown", sendMouse, { signal });
    video.addEventListener("pointerup", sendMouse, { signal });
    return;
  }

  let locked = document.pointerLockElement === video;
  let lastRawPosition: PointerEvent | undefined;
  let hasRawDeltas = false;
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
    lastRawPosition = undefined;
    hasRawDeltas = false;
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
    const held = pressed(e);
    const changed = buttons !== held;
    if (locked && !changed && !dx && !dy) return;
    if (changed && locked) flush();
    buttons = held;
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

  // Before pointer lock, relative mode needs every mousemove delta.
  // Under lock, some browsers expose raw events with zero movement.
  function mouseMove(e: MouseEvent) {
    syncLock();
    if (locked) {
      if (!hasRawDeltas) move(e);
    } else if (mode === "relative") sendMouse(e);
  }

  function pointerMotion(e: Event) {
    if (!(e instanceof PointerEvent)) return;
    syncLock();
    if (!locked && mode === "relative") return;
    if (e.pointerType !== "mouse") {
      cancelPosition();
      if (!locked && e.type === "pointermove" && e.pointerType === "pen" && e.isPrimary) send(e);
      return;
    }
    if (e.type === "pointerrawupdate") {
      if (!locked) lastRawPosition = e;
      else if (e.movementX || e.movementY) hasRawDeltas = true;
      move(e);
      return;
    }

    // A second button can change through pointermove alone. Under lock,
    // movement comes from raw reports or mousemove, never both.
    if (locked) {
      if (pressed(e) !== buttons) move(e, 0, 0);
      return;
    }
    // A pointermove can repeat the position just sent by pointerrawupdate.
    const previous = lastRawPosition;
    lastRawPosition = undefined;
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
    buttons = pressed(e);
  };
  const options = { signal, passive: true };
  video.addEventListener("pointerrawupdate", pointerMotion, options);
  video.addEventListener("pointermove", pointerMotion, options);
  video.addEventListener("mousemove", mouseMove, options);
  video.addEventListener("pointerdown", button, options);
  video.addEventListener("pointerup", button, options);
  video.addEventListener("pointercancel", button, options);
  video.addEventListener("pointerdown", sendMouse, { signal });
  video.addEventListener("pointerup", sendMouse, { signal });
  video.addEventListener("wheel", flush, options);
  window.addEventListener("blur", reset, options);
  document.addEventListener("visibilitychange", reset, options);
  // Finish the drag in its original mode before WebRTCVideo releases the
  // buttons in its non-capturing listener.
  document.addEventListener("pointerlockchange", syncLock, { signal, capture: true });
  signal.addEventListener("abort", reset, { once: true });

  return cancelPosition;
}
