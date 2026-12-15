import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ArrowSquareInIcon } from "@phosphor-icons/react/ArrowSquareIn";
import { ArrowSquareOutIcon } from "@phosphor-icons/react/ArrowSquareOut";
import { XIcon } from "@phosphor-icons/react/X";
import { AnimatePresence, motion } from "framer-motion";
import { KeyboardIcon } from "@solar-icons/react/linear/keyboard";

import { cx } from "@/cva.config";
import { useHidStore, useUiStore } from "@hooks/stores";
import useKeyboard from "@hooks/useKeyboard";
import useKeyboardLayout from "@hooks/useKeyboardLayout";
import { Button, LinkButton } from "@components/Button";
import { Panel } from "@components/Card";
import {
  type Board,
  enterClip,
  hasAltGr,
  keyFace,
  type KeyFace,
  type KeySlot,
  mainBoard,
  navigationBoard,
  shortLabels,
} from "@components/virtualKeyboardTemplates";
import PhoneKeyboard from "@components/VirtualKeyboardPhone";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { type KeyboardLayout } from "@/keyboardLayouts";
import { decodeModifiers, downKeyNames, keys, latchingKeys, modifiers } from "@/keyboardMappings";
import { m } from "@localizations/messages.js";

function CloseIcon({ className }: { className: string | undefined }) {
  return <XIcon className={className} weight="bold" />;
}

interface BoardViewProps {
  board: Board;
  layout: KeyboardLayout | null;
  layer: number;
  capsLock: boolean;
  downKeys: Set<string>;
  onPress: (code: string) => void;
  className?: string;
}

interface KeyViewProps {
  slot: KeySlot;
  board: Board;
  face: KeyFace;
  isChar: boolean;
  down: boolean;
  onPress: (code: string) => void;
}

const KeyView = memo(function KeyView({ slot, board, face, isChar, down, onPress }: KeyViewProps) {
  return (
    <div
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
          "relative flex h-full w-full cursor-pointer items-center justify-center rounded-md font-display leading-none text-ink transition-colors duration-75",
          down
            ? "bg-accent/20 dark:bg-accent/40"
            : isChar || slot.code === "Space"
              ? "bg-surface-strong/55 hover:bg-surface-strong dark:bg-surface"
              : "bg-surface-strong hover:brightness-95 dark:hover:brightness-125",
        )}
        style={slot.enter ? { clipPath: enterClip } : undefined}
      >
        {face.shift && (
          <span className="absolute top-[12%] left-[14%] text-[70%] text-ink-subtle">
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
          <span className="absolute right-[12%] bottom-[12%] text-[70%] text-accent-ink">
            {face.altGr}
          </span>
        )}
      </div>
    </div>
  );
});

function BoardView({
  board,
  layout,
  layer,
  capsLock,
  downKeys,
  onPress,
  className,
}: BoardViewProps) {
  const faces = useMemo(
    () =>
      board.keys.map(slot => {
        const face = keyFace(layout, slot.code, layer, capsLock);
        if (slot.w < 2 && shortLabels[slot.code]) face.main = shortLabels[slot.code];
        return face;
      }),
    [board, layout, layer, capsLock],
  );
  return (
    <div
      className={cx("@container relative", className)}
      style={{ aspectRatio: `${board.width} / ${board.height}` }}
      data-testid="virtual-keyboard-board"
    >
      {board.keys.map((slot, i) => (
        <KeyView
          key={slot.code}
          slot={slot}
          board={board}
          face={faces[i]}
          isChar={!!layout?.keys[slot.code] && slot.code !== "Space"}
          down={downKeys.has(slot.code)}
          onPress={onPress}
        />
      ))}
    </div>
  );
}

function KeyboardWrapper() {
  const keyboardRef = useRef<HTMLDivElement>(null);
  const { isAttachedVirtualKeyboardVisible, setAttachedVirtualKeyboardVisibility } = useUiStore();
  const { keyboardLedState, keysDownState, isVirtualKeyboardEnabled, setVirtualKeyboardEnabled } =
    useHidStore();
  const { handleKeyPress, executeMacro, typeText } = useKeyboard();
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

  const downKeys = useMemo(() => new Set(downKeyNames(keysDownState)), [keysDownState]);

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
  }, [detached, isVirtualKeyboardEnabled, endDrag, onDrag, startDrag]);

  const downKeysRef = useRef(downKeys);
  downKeysRef.current = downKeys;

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
        void handleKeyPress(hid, !downKeysRef.current.has(code));
        return;
      }

      void handleKeyPress(hid, true);
      setTimeout(() => void handleKeyPress(hid, false), 50);
    },
    [handleKeyPress],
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
        layout={layout}
        downKeys={downKeys}
        handleKeyPress={handleKeyPress}
        executeMacro={executeMacro}
        typeText={typeText}
      />
    );
  }

  const keyboard = (
    <div
      className={cx(
        detached ? "fixed top-0 left-0 z-10 w-[min(800px,95vw)] select-none" : "relative",
      )}
      ref={keyboardRef}
      style={{
        ...(detached ? { transform: `translate(${newPosition.x}px, ${newPosition.y}px)` } : {}),
      }}
    >
      <Panel
        className={cx(
          "overflow-hidden",
          !detached && "rounded-none border-t border-line shadow-none",
        )}
      >
        <div className="mx-auto max-w-[796px] px-2 pb-2.5">
          <div
            className={cx(
              "flex h-11 items-center justify-between gap-x-3 pl-1",
              detached && "cursor-grab active:cursor-grabbing",
            )}
          >
            <h2 className="truncate text-[13px] leading-5 font-medium text-ink select-none">
              {m.virtual_keyboard_header()}
            </h2>
            <div className="-mr-1 flex shrink-0 items-center gap-x-0.5">
              <div className="hidden md:block">
                <LinkButton
                  size="XS"
                  to="settings/input"
                  theme="blank"
                  text={layout?.name ?? ""}
                  LeadingIcon={KeyboardIcon}
                />
              </div>
              <Button
                size="XS"
                theme="blank"
                text={detached ? m.attach() : m.detach()}
                LeadingIcon={detached ? ArrowSquareInIcon : ArrowSquareOutIcon}
                onClick={() => setAttachedVirtualKeyboardVisibility(detached)}
              />
              <Button
                size="XS"
                theme="blank"
                LeadingIcon={CloseIcon}
                aria-label={m.hide()}
                onClick={() => setVirtualKeyboardEnabled(false)}
              />
            </div>
          </div>

          <div className="flex flex-col items-end gap-2 md:flex-row md:items-start">
            <BoardView board={board} className="w-full md:w-auto md:flex-[15]" {...boardProps} />
            <BoardView
              board={navigationBoard}
              className="w-1/3 md:w-auto md:flex-[3]"
              {...boardProps}
            />
          </div>
        </div>
      </Panel>
    </div>
  );

  if (detached) return isVirtualKeyboardEnabled ? keyboard : null;

  return (
    <div
      className="transition-[margin] duration-[450ms] ease-[cubic-bezier(0.32,0.72,0,1)]"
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
            transition={{ duration: 0.45, ease: [0.32, 0.72, 0, 1] }}
          >
            {keyboard}
          </motion.div>
        )}
      </AnimatePresence>
    </div>
  );
}

export default KeyboardWrapper;
