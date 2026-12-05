import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ChevronDownIcon } from "@heroicons/react/16/solid";
import { AnimatePresence, motion } from "framer-motion";
import { LuKeyboard } from "react-icons/lu";

import DetachIconRaw from "@/assets/detach-icon.svg";
import { cx } from "@/cva.config";
import { useHidStore, useUiStore } from "@hooks/stores";
import useKeyboard from "@hooks/useKeyboard";
import useKeyboardLayout from "@hooks/useKeyboardLayout";
import { Button, LinkButton } from "@components/Button";
import Card from "@components/Card";
import {
  type Board,
  combinations,
  enterClip,
  hasAltGr,
  keyFace,
  type KeySlot,
  mainBoard,
  navigationBoard,
  shortLabels,
} from "@components/virtualKeyboardTemplates";
import PhoneKeyboard from "@components/VirtualKeyboardPhone";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { type KeyboardLayout } from "@/keyboardLayouts";
import { decodeModifiers, keys, latchingKeys, modifiers } from "@/keyboardMappings";
import { m } from "@localizations/messages.js";

export const DetachIcon = ({ className }: { className?: string }) => {
  return <img src={DetachIconRaw} alt="Detach Icon" className={className} />;
};

interface BoardViewProps {
  board: Board;
  layout: KeyboardLayout | null;
  layer: number;
  capsLock: boolean;
  downKeys: Set<string>;
  onPress: (code: string) => void;
  className?: string;
}

function BoardView({
  board,
  layout,
  layer,
  capsLock,
  downKeys,
  onPress,
  className,
}: BoardViewProps) {
  return (
    <div
      className={cx("@container relative", className)}
      style={{ aspectRatio: `${board.width} / ${board.height}` }}
      data-testid="virtual-keyboard-board"
    >
      {board.keys.map((slot: KeySlot) => {
        const face = keyFace(layout, slot.code, layer, capsLock);
        if (slot.w < 2 && shortLabels[slot.code]) face.main = shortLabels[slot.code];
        const isChar = !!layout?.keys[slot.code] && slot.code !== "Space";
        return (
          <div
            key={slot.code}
            role="button"
            tabIndex={-1}
            aria-label={face.main || slot.code}
            data-code={slot.code}
            className="absolute select-none"
            style={{
              padding: `calc(100cqw / ${board.width} * 0.04)`,
              left: `${(slot.x / board.width) * 100}%`,
              top: `${(slot.y / board.height) * 100}%`,
              width: `${(slot.w / board.width) * 100}%`,
              height: `${(slot.h / board.height) * 100}%`,
              fontSize: `calc(100cqw / ${board.width} * ${isChar ? 0.4 : 0.24})`,
            }}
            onPointerDown={e => {
              e.preventDefault();
              e.stopPropagation();
              onPress(slot.code);
            }}
          >
            <div
              className={cx(
                "relative flex h-full w-full cursor-pointer items-center justify-center rounded-md border border-slate-800/25 font-display leading-none shadow-xs",
                downKeys.has(slot.code)
                  ? "bg-blue-200 dark:bg-blue-700"
                  : "bg-white hover:bg-slate-100 dark:bg-slate-800 dark:hover:bg-slate-600",
                "text-slate-800 dark:text-slate-100",
              )}
              style={slot.enter ? { clipPath: enterClip } : undefined}
            >
              {face.shift && (
                <span className="absolute top-[12%] left-[14%] text-[70%] text-slate-500 dark:text-slate-400">
                  {face.shift}
                </span>
              )}
              <span
                className={cx("truncate px-[4%]", {
                  "text-amber-600 dark:text-amber-400": face.dead,
                  "absolute bottom-[14%] left-[14%]": !!face.shift,
                })}
                style={slot.enter ? { marginBottom: "45%", marginLeft: "15%" } : undefined}
              >
                {face.main}
              </span>
              {face.altGr && (
                <span className="absolute right-[12%] bottom-[12%] text-[70%] text-blue-600 dark:text-blue-400">
                  {face.altGr}
                </span>
              )}
            </div>
          </div>
        );
      })}
    </div>
  );
}

function KeyboardWrapper() {
  const keyboardRef = useRef<HTMLDivElement>(null);
  const { isAttachedVirtualKeyboardVisible, setAttachedVirtualKeyboardVisibility } = useUiStore();
  const { keyboardLedState, keysDownState, isVirtualKeyboardEnabled, setVirtualKeyboardEnabled } =
    useHidStore();
  const { handleKeyPress, executeMacro } = useKeyboard();
  const layout = useKeyboardLayout();
  const isPhone = usePhoneLayout();
  const detached = !isAttachedVirtualKeyboardVisible;

  const [isDragging, setIsDragging] = useState(false);
  const [position, setPosition] = useState({ x: 0, y: 0 });
  const [newPosition, setNewPosition] = useState({ x: 0, y: 0 });

  const layer = useMemo(() => {
    const { isShiftActive, isAltGrActive } = decodeModifiers(keysDownState.modifier);
    const altGr = isAltGrActive && !!layout && hasAltGr(layout);
    return (isShiftActive ? 1 : 0) + (altGr ? 2 : 0);
  }, [keysDownState, layout]);

  const downKeys = useMemo(() => {
    const mask = keysDownState.modifier || 0;
    const down = new Set<string>();
    for (const [name, bit] of Object.entries(modifiers)) {
      if ((mask & bit) !== 0) down.add(name);
    }
    const codes = keysDownState.keys || [];
    for (const [name, code] of Object.entries(keys)) {
      if (codes.includes(code)) down.add(name);
    }
    return down;
  }, [keysDownState]);

  const board = useMemo(() => mainBoard(layout?.template ?? "ansi"), [layout]);

  const startDrag = useCallback((e: MouseEvent | TouchEvent) => {
    if (!keyboardRef.current) return;
    if (e instanceof TouchEvent && e.touches.length > 1) return;
    if ((e.target as HTMLElement).closest("[data-code], button, a")) return;
    setIsDragging(true);

    const clientX = e instanceof TouchEvent ? e.touches[0].clientX : e.clientX;
    const clientY = e instanceof TouchEvent ? e.touches[0].clientY : e.clientY;

    const rect = keyboardRef.current.getBoundingClientRect();
    setPosition({
      x: clientX - rect.left,
      y: clientY - rect.top,
    });
  }, []);

  const onDrag = useCallback(
    (e: MouseEvent | TouchEvent) => {
      if (!keyboardRef.current) return;
      if (isDragging) {
        const clientX = e instanceof TouchEvent ? e.touches[0].clientX : e.clientX;
        const clientY = e instanceof TouchEvent ? e.touches[0].clientY : e.clientY;

        const newX = clientX - position.x;
        const newY = clientY - position.y;

        const rect = keyboardRef.current.getBoundingClientRect();
        const maxX = window.innerWidth - rect.width;
        const maxY = window.innerHeight - rect.height;

        setNewPosition({
          x: Math.min(maxX, Math.max(0, newX)),
          y: Math.min(maxY, Math.max(0, newY)),
        });
      }
    },
    [isDragging, position.x, position.y],
  );

  const endDrag = useCallback(() => {
    setIsDragging(false);
  }, []);

  useEffect(() => {
    if (!detached) return;

    const handle = keyboardRef.current;
    if (handle) {
      handle.addEventListener("touchstart", startDrag);
      handle.addEventListener("mousedown", startDrag);
    }

    document.addEventListener("mouseup", endDrag);
    document.addEventListener("touchend", endDrag);

    document.addEventListener("mousemove", onDrag);
    document.addEventListener("touchmove", onDrag);

    return () => {
      if (handle) {
        handle.removeEventListener("touchstart", startDrag);
        handle.removeEventListener("mousedown", startDrag);
      }

      document.removeEventListener("mouseup", endDrag);
      document.removeEventListener("touchend", endDrag);

      document.removeEventListener("mousemove", onDrag);
      document.removeEventListener("touchmove", onDrag);
    };
  }, [detached, endDrag, onDrag, startDrag]);

  const onPress = useCallback(
    (code: string) => {
      const hid = keys[code as keyof typeof keys];
      if (hid === undefined) return;

      if (latchingKeys.includes(code)) {
        void handleKeyPress(hid, true);
        setTimeout(() => void handleKeyPress(hid, false), 100);
        return;
      }

      if (code in modifiers) {
        void handleKeyPress(hid, !downKeys.has(code));
        return;
      }

      void handleKeyPress(hid, true);
      setTimeout(() => void handleKeyPress(hid, false), 50);
    },
    [handleKeyPress, downKeys],
  );

  const boardProps = {
    layout,
    layer,
    capsLock: keyboardLedState.caps_lock,
    downKeys,
    onPress,
  };

  if (isPhone) {
    return (
      <PhoneKeyboard
        visible={isVirtualKeyboardEnabled}
        layout={layout}
        downKeys={downKeys}
        handleKeyPress={handleKeyPress}
        executeMacro={executeMacro}
        onHide={() => setVirtualKeyboardEnabled(false)}
      />
    );
  }

  return (
    <div
      className="transition-all duration-500 ease-in-out"
      style={{
        marginBottom: isVirtualKeyboardEnabled ? "0px" : `-${350}px`,
      }}
    >
      <AnimatePresence>
        {isVirtualKeyboardEnabled && (
          <motion.div
            initial={{ opacity: 0, y: "100%" }}
            animate={{ opacity: 1, y: "0%" }}
            exit={{ opacity: 0, y: "100%" }}
            transition={{
              duration: 0.5,
              ease: "easeInOut",
            }}
          >
            <div
              className={cx(
                detached ? "fixed top-0 left-0 z-10 w-[min(800px,95vw)] select-none" : "relative",
              )}
              ref={keyboardRef}
              style={{
                ...(detached
                  ? { transform: `translate(${newPosition.x}px, ${newPosition.y}px)` }
                  : {}),
              }}
            >
              <Card
                className={cx("overflow-hidden", {
                  "rounded-none": !detached,
                })}
              >
                <div className="flex items-center justify-center border-b border-b-slate-800/30 bg-white px-2 py-4 dark:border-b-slate-300/20 dark:bg-slate-800">
                  <div className="absolute left-2 flex items-center gap-x-2">
                    {isAttachedVirtualKeyboardVisible ? (
                      <Button
                        size="XS"
                        theme="light"
                        text={m.detach()}
                        onClick={() => setAttachedVirtualKeyboardVisibility(false)}
                      />
                    ) : (
                      <Button
                        size="XS"
                        theme="light"
                        text={m.attach()}
                        onClick={() => setAttachedVirtualKeyboardVisibility(true)}
                      />
                    )}
                  </div>
                  <h2 className="self-center font-sans text-sm leading-none font-medium text-slate-700 select-none dark:text-slate-300">
                    {m.virtual_keyboard_header()}
                  </h2>
                  <div className="absolute right-2 flex items-center gap-x-2">
                    <div className="hidden items-center gap-x-2 md:flex">
                      <LinkButton
                        size="XS"
                        to="settings/keyboard"
                        theme="light"
                        text={layout?.name ?? ""}
                        LeadingIcon={LuKeyboard}
                      />
                      <div className="h-[20px] w-px bg-slate-800/20 dark:bg-slate-200/20" />
                    </div>

                    <Button
                      size="XS"
                      theme="light"
                      text={m.hide()}
                      LeadingIcon={ChevronDownIcon}
                      onClick={() => setVirtualKeyboardEnabled(false)}
                    />
                  </div>
                </div>

                <div className="space-y-2 bg-blue-50/80 p-2 dark:bg-slate-700">
                  <div className="mx-auto flex max-w-[780px] flex-wrap gap-2">
                    {combinations.map(combination => (
                      <Button
                        key={combination.label}
                        size="XS"
                        theme="light"
                        text={combination.label}
                        onClick={() => void executeMacro(combination.steps)}
                      />
                    ))}
                  </div>
                  <div className="mx-auto flex max-w-[780px] flex-col items-end gap-2 md:flex-row md:items-start">
                    <BoardView
                      board={board}
                      className="w-full md:w-auto md:flex-[15]"
                      {...boardProps}
                    />
                    <BoardView
                      board={navigationBoard}
                      className="w-1/3 md:w-auto md:flex-[3]"
                      {...boardProps}
                    />
                  </div>
                </div>
              </Card>
            </div>
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

export default KeyboardWrapper;
