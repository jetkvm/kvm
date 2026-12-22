import { useCallback, useEffect, useMemo, useRef } from "react";

import { FULL_AREA, watchPicture } from "./pictureArea";
import { useMouseMode, useMouseStore, useSettingsStore, useVideoStore } from "./stores";
import { createTouchPointer } from "./touchPointer";
import { useHidRpc } from "./useHidRpc";

export type PointerSample = Pick<MouseEvent, "offsetX" | "offsetY" | "buttons">;

export type MouseMotion = PointerSample & Pick<MouseEvent, "movementX" | "movementY">;

export interface AbsMouseMoveHandlerProps {
  videoClientWidth: number;
  videoClientHeight: number;
  videoWidth: number;
  videoHeight: number;
}

export default function useMouse() {
  // states
  const setMousePosition = useMouseStore(state => state.setMousePosition);
  const setMouseMove = useMouseStore(state => state.setMouseMove);
  const mouseMode = useMouseMode();
  const pointerType = useMouseStore(state => state.pointerType);
  // Wheel throttling must not restart the listener and drop queued movement.
  const nextScrollAt = useRef(0);

  const { scrollThrottling, invertScroll, pointerArea } = useSettingsStore();
  const videoElement = useVideoStore(state => state.videoElement);

  // Track last absolute mouse position for resetMousePosition
  const lastAbsPos = useRef({ x: 0, y: 0 });
  const absButtons = useRef(0);

  // RPC hooks
  const { reportAbsMouseEvent, reportRelMouseEvent, reportWheelEvent } = useHidRpc();
  const touchPointer = useMemo(
    () =>
      mouseMode === "absolute" && pointerType === "touch"
        ? createTouchPointer(reportAbsMouseEvent)
        : null,
    [mouseMode, pointerType, reportAbsMouseEvent],
  );
  useEffect(() => () => touchPointer?.lift(), [touchPointer]);

  const picture = useRef(FULL_AREA);
  const inPicture =
    pointerArea === "picture" &&
    mouseMode === "absolute" &&
    (pointerType === "pen" || pointerType === "touch");
  useEffect(() => {
    if (!inPicture || !videoElement) return;
    const stop = watchPicture(videoElement, area => {
      if (!absButtons.current) picture.current = area;
    });
    return () => {
      stop();
      picture.current = FULL_AREA;
    };
  }, [inPicture, videoElement]);
  // Mouse-related

  const sendRelMouseMovement = useCallback(
    (x: number, y: number, buttons: number) => {
      // if we ignore the event, double-click will not work
      // if (x === 0 && y === 0 && buttons === 0) return;
      // Keep L/R/M/X1/X2; drop pen-eraser and any future high bits.
      const b = buttons & 0x1f;
      let dx = Math.trunc(x);
      let dy = Math.trunc(y);
      do {
        const stepX = Math.max(-127, Math.min(127, dx));
        const stepY = Math.max(-127, Math.min(127, dy));
        reportRelMouseEvent(stepX, stepY, b);
        dx -= stepX;
        dy -= stepY;
      } while (dx !== 0 || dy !== 0);
      setMouseMove({ x, y, buttons: b });
    },
    [reportRelMouseEvent, setMouseMove],
  );

  const releaseRelMouseButtons = useCallback(
    () => sendRelMouseMovement(0, 0, 0),
    [sendRelMouseMovement],
  );

  const getRelMouseMoveHandler = useCallback(
    () => (e: MouseMotion) => {
      // Send mouse movement
      const { buttons } = e;
      sendRelMouseMovement(e.movementX, e.movementY, buttons);
    },
    [sendRelMouseMovement],
  );

  const sendAbsMouseMovement = useCallback(
    (x: number, y: number, buttons: number) => {
      if (mouseMode !== "absolute") return;
      // Keep L/R/M/X1/X2; drop pen-eraser and any future high bits.
      const b = buttons & 0x1f;
      absButtons.current = b;
      if (touchPointer) touchPointer.move(x, y, b);
      else reportAbsMouseEvent(x, y, b);
      // We set that for the debug info bar
      setMousePosition(x, y);
      lastAbsPos.current = { x, y };
    },
    [reportAbsMouseEvent, setMousePosition, mouseMode, touchPointer],
  );

  const getAbsMouseMoveHandler = useCallback(
    ({ videoClientWidth, videoClientHeight, videoWidth, videoHeight }: AbsMouseMoveHandlerProps) =>
      (e: PointerSample) => {
        if (!videoClientWidth || !videoClientHeight) return;
        if (mouseMode !== "absolute") return;

        // Get the aspect ratios of the video element and the video stream
        const videoElementAspectRatio = videoClientWidth / videoClientHeight;
        const videoStreamAspectRatio = videoWidth / videoHeight;

        // Calculate the effective video display area
        let effectiveWidth = videoClientWidth;
        let effectiveHeight = videoClientHeight;
        let offsetX = 0;
        let offsetY = 0;

        if (videoElementAspectRatio > videoStreamAspectRatio) {
          // Pillarboxing: black bars on the left and right
          effectiveWidth = videoClientHeight * videoStreamAspectRatio;
          offsetX = (videoClientWidth - effectiveWidth) / 2;
        } else if (videoElementAspectRatio < videoStreamAspectRatio) {
          // Letterboxing: black bars on the top and bottom
          effectiveHeight = videoClientWidth / videoStreamAspectRatio;
          offsetY = (videoClientHeight - effectiveHeight) / 2;
        }

        const bars = picture.current;
        offsetX += effectiveWidth * bars.x;
        offsetY += effectiveHeight * bars.y;
        effectiveWidth *= 1 - 2 * bars.x;
        effectiveHeight *= 1 - 2 * bars.y;
        const outside =
          e.offsetX < offsetX ||
          e.offsetX > offsetX + effectiveWidth ||
          e.offsetY < offsetY ||
          e.offsetY > offsetY + effectiveHeight;
        if (bars !== FULL_AREA && outside && !absButtons.current) return;

        // Clamp mouse position within the effective video boundaries
        const clampedX = Math.min(Math.max(offsetX, e.offsetX), offsetX + effectiveWidth);
        const clampedY = Math.min(Math.max(offsetY, e.offsetY), offsetY + effectiveHeight);

        // Map clamped mouse position to the video stream's coordinate system
        const relativeX = (clampedX - offsetX) / effectiveWidth;
        const relativeY = (clampedY - offsetY) / effectiveHeight;

        // Convert to HID absolute coordinate system (0-32767 range)
        const x = Math.round(relativeX * 32767);
        const y = Math.round(relativeY * 32767);

        // Send mouse movement
        const { buttons } = e;
        sendAbsMouseMovement(x, y, buttons);
      },
    [mouseMode, sendAbsMouseMovement],
  );

  const scrollBy = useCallback(
    (stepsY: number, stepsX: number) => {
      if (scrollThrottling && performance.now() < nextScrollAt.current) return;

      const clamp = (steps: number) => Math.max(-127, Math.min(127, steps));

      // Negate Y: browser deltaY positive = scroll down, HID Wheel positive = scroll up
      const wheelY = (invertScroll ? 1 : -1) * clamp(stepsY);
      // X conventions already match (positive = right), but macOS Natural Scrolling
      // inverts both axes at OS level, so we negate X to counteract when inverted
      const wheelX = (invertScroll ? -1 : 1) * clamp(stepsX);

      if (wheelY === 0 && wheelX === 0) return;

      if (touchPointer) touchPointer.wheel(wheelY, wheelX);
      else reportWheelEvent(wheelY, wheelX);

      if (scrollThrottling) nextScrollAt.current = performance.now() + scrollThrottling;
    },
    [reportWheelEvent, scrollThrottling, invertScroll, touchPointer],
  );

  const getMouseWheelHandler = useCallback(
    () => (e: WheelEvent) => {
      const steps = (delta: number) => (Math.abs(delta) >= 100 ? delta / 100 : Math.sign(delta));
      scrollBy(steps(e.deltaY), steps(e.deltaX));
    },
    [scrollBy],
  );

  const resetMousePosition = useCallback(() => {
    touchPointer?.lift();
    sendAbsMouseMovement(lastAbsPos.current.x, lastAbsPos.current.y, 0);
  }, [sendAbsMouseMovement, touchPointer]);

  return {
    getRelMouseMoveHandler,
    getAbsMouseMoveHandler,
    getMouseWheelHandler,
    scrollBy,
    resetMousePosition,
    releaseRelMouseButtons,
  };
}
