import { RefObject, useEffect, useRef, useState } from "react";

import { cx } from "@/cva.config";
import { haptic, tapSlop } from "@components/VirtualKeyboardPhone";
import { useDevicePixelRatio } from "@hooks/useDevicePixelRatio";
import type { PointerSample } from "@hooks/useMouse";

const holdMs = 300;
const doubleTapMs = 350;
const doubleTapSlop = 30;
const scrollStep = 10;
const twoFingerTapMs = 250;
const maxZoom = 5;
const loupeSize = 128;
const loupeZoom = 3;
const loupeGap = 40;
const loupeMargin = 8;

interface Point {
  x: number;
  y: number;
  clientX: number;
  clientY: number;
}

interface View {
  zoom: number;
  x: number;
  y: number;
}

interface Pinch {
  spread: number;
  mid: Point;
  zoom: number;
  at: number;
  moved: boolean;
  originX: number;
  originY: number;
  localX: number;
  localY: number;
}

function midpoint(a: Point, b: Point): Point {
  return {
    x: (a.x + b.x) / 2,
    y: (a.y + b.y) / 2,
    clientX: (a.clientX + b.clientX) / 2,
    clientY: (a.clientY + b.clientY) / 2,
  };
}

const spread = (a: Point, b: Point) => Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY);

export default function VideoTouch({
  video,
  enabled,
  send,
  scroll,
}: {
  video: RefObject<HTMLVideoElement | null>;
  enabled: boolean;
  send: (sample: PointerSample) => void;
  scroll: (stepsY: number, stepsX: number) => void;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const loupe = useRef<HTMLDivElement>(null);
  const sendRef = useRef(send);
  const scrollRef = useRef(scroll);
  const [loupeOn, setLoupeOn] = useState(false);
  const dpr = useDevicePixelRatio();

  useEffect(() => {
    sendRef.current = send;
    scrollRef.current = scroll;
  }, [send, scroll]);

  useEffect(() => {
    const element = video.current;
    if (!enabled || !element) return;

    const touches = new Map<number, Point>();
    let mode: "none" | "tap" | "loupe" | "scroll" | "pinch" | "done" = "none";
    let start: Point | null = null;
    let last: { at: Point; time: number } | null = null;
    let again: Point | null = null;
    let held = 0;
    let swipe: { from: Point; vertical: boolean; rest: number } | null = null;
    let pinch: Pinch | null = null;
    let view: View = { zoom: 1, x: 0, y: 0 };
    let hold: ReturnType<typeof setTimeout> | undefined;
    let frame = 0;
    let source: { ctx: CanvasRenderingContext2D; scale: number; left: number; top: number } | null =
      null;

    const point = (e: PointerEvent): Point => ({
      x: e.offsetX,
      y: e.offsetY,
      clientX: e.clientX,
      clientY: e.clientY,
    });

    const move = (at: Point, buttons = 0) =>
      sendRef.current({ offsetX: at.x, offsetY: at.y, buttons });

    const click = (at: Point, button: number, time: number) => {
      move(at, button);
      move(at);
      last = button === 1 ? { at, time } : null;
    };

    const apply = () => {
      element.style.transformOrigin = "0 0";
      element.style.transform =
        view.zoom === 1 ? "" : `translate(${view.x}px, ${view.y}px) scale(${view.zoom})`;
    };

    const draw = () => {
      if (mode !== "loupe" || !start || !source) return;
      frame = requestAnimationFrame(draw);
      const { ctx, scale, left, top } = source;
      const span = loupeSize / loupeZoom / (scale * view.zoom);
      const size = ctx.canvas.width;
      ctx.fillStyle = "#0f172a";
      ctx.fillRect(0, 0, size, size);
      ctx.drawImage(
        element,
        (start.x - left) / scale - span / 2,
        (start.y - top) / scale - span / 2,
        span,
        span,
        0,
        0,
        size,
        size,
      );
    };

    const place = () => {
      const style = loupe.current?.style;
      if (!start || !style) return;
      let left = start.clientX - loupeSize / 2;
      let top = start.clientY - loupeSize - loupeGap;
      if (top < loupeMargin) {
        top = loupeMargin;
        left =
          start.clientX > window.innerWidth / 2
            ? start.clientX - loupeSize - loupeGap
            : start.clientX + loupeGap;
      }
      left = Math.min(Math.max(left, loupeMargin), window.innerWidth - loupeSize - loupeMargin);
      style.left = `${left}px`;
      style.top = `${top}px`;
    };

    const startLoupe = (button = 0) => {
      const ctx = canvas.current?.getContext("2d");
      if (!ctx || !element.videoWidth || !start) return;
      const scale = Math.min(
        element.clientWidth / element.videoWidth,
        element.clientHeight / element.videoHeight,
      );
      source = {
        ctx,
        scale,
        left: (element.clientWidth - element.videoWidth * scale) / 2,
        top: (element.clientHeight - element.videoHeight * scale) / 2,
      };
      mode = "loupe";
      held = button;
      haptic();
      place();
      setLoupeOn(true);
      move(start, held);
      frame = requestAnimationFrame(draw);
    };

    const stopLoupe = () => {
      if (held && start) move(start);
      held = 0;
      clearTimeout(hold);
      cancelAnimationFrame(frame);
      source = null;
      setLoupeOn(false);
    };

    const settle = () => {
      if (touches.size) {
        mode = "done";
        return;
      }
      mode = "none";
      start = null;
      pinch = null;
      swipe = null;
    };

    const onDown = (e: PointerEvent) => {
      if (e.pointerType !== "touch") return;
      e.preventDefault();
      element.setPointerCapture(e.pointerId);
      touches.set(e.pointerId, point(e));

      if (touches.size === 1) {
        mode = "tap";
        start = point(e);
        const near =
          last &&
          e.timeStamp - last.time < doubleTapMs &&
          Math.hypot(start.clientX - last.at.clientX, start.clientY - last.at.clientY) <
            doubleTapSlop;
        again = near && last ? last.at : null;
        hold = setTimeout(() => {
          if (mode !== "tap") return;
          if (again) start = again;
          startLoupe(again ? 1 : 0);
        }, holdMs);
        return;
      }

      stopLoupe();
      if (touches.size !== 2 || mode === "loupe") {
        mode = "done";
        return;
      }
      const [a, b] = [...touches.values()];
      const mid = midpoint(a, b);
      const rect = element.getBoundingClientRect();
      const originX = mid.clientX - (rect.left - view.x);
      const originY = mid.clientY - (rect.top - view.y);
      mode = "pinch";
      pinch = {
        spread: spread(a, b),
        mid,
        zoom: view.zoom,
        at: e.timeStamp,
        moved: false,
        originX,
        originY,
        localX: (originX - view.x) / view.zoom,
        localY: (originY - view.y) / view.zoom,
      };
    };

    const onMove = (e: PointerEvent) => {
      if (!touches.has(e.pointerId)) return;
      touches.set(e.pointerId, point(e));

      if (mode === "tap" && start) {
        const dx = e.clientX - start.clientX;
        const dy = e.clientY - start.clientY;
        if (Math.hypot(dx, dy) <= tapSlop) return;
        clearTimeout(hold);
        if (again) {
          start = again;
          mode = "done";
          startLoupe(1);
        } else {
          mode = "scroll";
          swipe = { from: point(e), vertical: Math.abs(dy) >= Math.abs(dx), rest: 0 };
          move(start);
          return;
        }
      }

      if (mode === "scroll" && swipe) {
        const at = point(e);
        swipe.rest += swipe.vertical
          ? swipe.from.clientY - at.clientY
          : swipe.from.clientX - at.clientX;
        swipe.from = at;
        const steps = Math.trunc(swipe.rest / scrollStep);
        if (!steps) return;
        swipe.rest -= steps * scrollStep;
        scrollRef.current(swipe.vertical ? steps : 0, swipe.vertical ? 0 : steps);
        return;
      }

      if (mode === "loupe") {
        start = point(e);
        place();
        move(start, held);
        return;
      }

      if (mode === "pinch" && pinch && touches.size === 2) {
        const [a, b] = [...touches.values()];
        const mid = midpoint(a, b);
        const ratio = spread(a, b) / pinch.spread;
        const shiftX = mid.clientX - pinch.mid.clientX;
        const shiftY = mid.clientY - pinch.mid.clientY;
        const still =
          Math.abs(ratio - 1) * pinch.spread < tapSlop && Math.hypot(shiftX, shiftY) < tapSlop;
        if (!pinch.moved && still) return;
        pinch.moved = true;
        const zoom = Math.min(maxZoom, Math.max(1, pinch.zoom * ratio));
        const x = pinch.originX + shiftX - zoom * pinch.localX;
        const y = pinch.originY + shiftY - zoom * pinch.localY;
        view = {
          zoom,
          x: Math.min(0, Math.max(element.clientWidth * (1 - zoom), x)),
          y: Math.min(0, Math.max(element.clientHeight * (1 - zoom), y)),
        };
        apply();
      }
    };

    const onUp = (e: PointerEvent) => {
      if (!touches.delete(e.pointerId)) return;

      if (mode === "tap" && start) {
        clearTimeout(hold);
        click(again ?? start, 1, e.timeStamp);
      } else if (mode === "loupe" && start) {
        if (!held) click(start, 1, e.timeStamp);
        stopLoupe();
      } else if (
        mode === "pinch" &&
        pinch &&
        !pinch.moved &&
        e.timeStamp - pinch.at < twoFingerTapMs
      ) {
        const [other] = [...touches.values()];
        if (other) click(midpoint(other, point(e)), 2, e.timeStamp);
      }
      settle();
    };

    const onCancel = (e: PointerEvent) => {
      touches.delete(e.pointerId);
      stopLoupe();
      settle();
    };

    const abort = new AbortController();
    const options = { signal: abort.signal };
    element.addEventListener("pointerdown", onDown, options);
    element.addEventListener("pointermove", onMove, options);
    element.addEventListener("pointerup", onUp, options);
    element.addEventListener("pointercancel", onCancel, options);
    element.addEventListener("touchend", e => e.preventDefault(), { ...options, passive: false });
    return () => {
      abort.abort();
      stopLoupe();
      view = { zoom: 1, x: 0, y: 0 };
      apply();
    };
  }, [enabled, video]);

  return (
    <div
      ref={loupe}
      data-testid="video-loupe"
      className={cx(
        "pointer-events-none fixed z-50 overflow-hidden rounded-full shadow-xl ring-2 ring-white/90",
        { hidden: !loupeOn },
      )}
      style={{ width: loupeSize, height: loupeSize }}
    >
      <canvas
        ref={canvas}
        width={loupeSize * dpr}
        height={loupeSize * dpr}
        className="h-full w-full"
      />
      <div className="absolute top-1/2 left-1/2 h-4 w-px -translate-1/2 bg-red-500" />
      <div className="absolute top-1/2 left-1/2 h-px w-4 -translate-1/2 bg-red-500" />
    </div>
  );
}
