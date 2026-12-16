import { useCallback, useRef, useState } from "react";

import { useMouseMode, useMouseStore, useSettingsStore } from "./stores";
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
  const { setMousePosition, setMouseMove } = useMouseStore();
  const mouseMode = useMouseMode();
  const [blockWheelEvent, setBlockWheelEvent] = useState(false);

  const { scrollThrottling, invertScroll } = useSettingsStore();

  // Track last absolute mouse position for resetMousePosition
  const lastAbsPos = useRef({ x: 0, y: 0 });

  // RPC hooks
  const { reportAbsMouseEvent, reportRelMouseEvent, reportWheelEvent } = useHidRpc();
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
      reportAbsMouseEvent(x, y, b);
      // We set that for the debug info bar
      setMousePosition(x, y);
      lastAbsPos.current = { x, y };
    },
    [reportAbsMouseEvent, setMousePosition, mouseMode],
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
      if (scrollThrottling && blockWheelEvent) {
        return;
      }

      const clamp = (steps: number) => Math.max(-127, Math.min(127, steps));

      // Negate Y: browser deltaY positive = scroll down, HID Wheel positive = scroll up
      const wheelY = (invertScroll ? 1 : -1) * clamp(stepsY);
      // X conventions already match (positive = right), but macOS Natural Scrolling
      // inverts both axes at OS level, so we negate X to counteract when inverted
      const wheelX = (invertScroll ? -1 : 1) * clamp(stepsX);

      if (wheelY === 0 && wheelX === 0) return;

      reportWheelEvent(wheelY, wheelX);

      // Apply blocking delay based of throttling settings
      if (scrollThrottling && !blockWheelEvent) {
        setBlockWheelEvent(true);
        setTimeout(() => setBlockWheelEvent(false), scrollThrottling);
      }
    },
    [reportWheelEvent, blockWheelEvent, scrollThrottling, invertScroll],
  );

  const getMouseWheelHandler = useCallback(
    () => (e: WheelEvent) => {
      const steps = (delta: number) => (Math.abs(delta) >= 100 ? delta / 100 : Math.sign(delta));
      scrollBy(steps(e.deltaY), steps(e.deltaX));
    },
    [scrollBy],
  );

  const resetMousePosition = useCallback(() => {
    sendAbsMouseMovement(lastAbsPos.current.x, lastAbsPos.current.y, 0);
  }, [sendAbsMouseMovement]);

  return {
    getRelMouseMoveHandler,
    getAbsMouseMoveHandler,
    getMouseWheelHandler,
    scrollBy,
    resetMousePosition,
    releaseRelMouseButtons,
  };
}
