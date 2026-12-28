import { ArrowSquareInIcon } from "@phosphor-icons/react/ArrowSquareIn";
import { ArrowSquareOutIcon } from "@phosphor-icons/react/ArrowSquareOut";
import { XIcon } from "@phosphor-icons/react/X";
import { KeyboardIcon } from "@solar-icons/react/linear/keyboard";
import { VolumeCrossIcon } from "@solar-icons/react/linear/volume-cross";
import { VolumeLoudIcon } from "@solar-icons/react/linear/volume-loud";
import { AnimatePresence, motion } from "framer-motion";
import { type CSSProperties, memo, useCallback, useEffect, useMemo, useRef, useState } from "react";

import { cx } from "@/cva.config";
import { type KeyboardLayout } from "@/keyboardLayouts";
import {
  decodeModifiers,
  downKeyNames,
  eventKeyCode,
  isEditableTarget,
  isTypingField,
  keys,
  latchingKeys,
  modifiers,
} from "@/keyboardMappings";
import { Button, LinkButton } from "@components/Button";
import { Panel } from "@components/Card";
import { type KeyboardTheme, keyboardTheme, type KeyTone } from "@components/keyboardThemes";
import { playKeySound, prepareKeySound } from "@components/keyboardThemes/sound";
import { MacroStrip } from "@components/MacroBar";
import PhoneKeyboard from "@components/VirtualKeyboardPhone";
import {
  type Board,
  hasAltGr,
  keyFace,
  type KeyFace,
  type KeySlot,
  mainBoard,
  navigationBoard,
} from "@components/virtualKeyboardTemplates";
import {
  useHidStore,
  useKeyWearStore,
  useSettingsStore,
  useUiStore,
  useVideoStore,
} from "@hooks/stores";
import { useJsonRpc } from "@hooks/useJsonRpc";
import useKeyboard from "@hooks/useKeyboard";
import useKeyboardLayout from "@hooks/useKeyboardLayout";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { m } from "@localizations/messages.js";

function CloseIcon({ className }: { className: string | undefined }) {
  return <XIcon className={className} weight="bold" />;
}

const noKeys = new Set<string>();

const fullShinePresses = 20000;

function shineOf(presses: number | undefined) {
  return presses ? Math.round(Math.min(1, Math.sqrt(presses / fullShinePresses)) * 50) / 50 : 0;
}

function useTargetPower(watch: boolean) {
  const signal = useVideoStore(state => state.hdmiState) === "ready";
  const atx = useUiStore(state => state.activeExtension) === "atx-power";
  const setActiveExtension = useUiStore(state => state.setActiveExtension);
  const [atxPower, setAtxPower] = useState<boolean | null>(null);
  const { send } = useJsonRpc(function onRequest(request) {
    if (request.method === "atxState") setAtxPower((request.params as { power: boolean }).power);
  });
  useEffect(() => {
    if (!watch) return;
    send("getActiveExtension", {}, extension => {
      if (!("error" in extension)) setActiveExtension(extension.result as string);
    });
  }, [watch, send, setActiveExtension]);
  useEffect(() => {
    if (!watch || !atx) return;
    send("getATXState", {}, state => {
      if (!("error" in state)) setAtxPower((state.result as { power: boolean }).power);
    });
  }, [watch, atx, send]);
  return (atx ? atxPower : null) ?? signal;
}

function variance(code: string, salt: number) {
  let hash = salt;
  for (let i = 0; i < code.length; i++) hash = Math.imul(hash ^ code.charCodeAt(i), 16777619);
  return (((hash >>> 8) % 2001) - 1000) / 1000;
}

interface BoardViewProps {
  board: Board;
  theme: KeyboardTheme;
  layout: KeyboardLayout | null;
  layer: number;
  capsLock: boolean;
  downKeys: Set<string>;
  onPress?: (code: string) => void;
  onRelease?: (code: string) => void;
  className?: string;
}

interface KeyViewProps {
  slot: KeySlot;
  board: Board;
  face: KeyFace;
  tone: KeyTone;
  isChar: boolean;
  down: boolean;
  shine: number;
  onPress?: (code: string) => void;
  onRelease?: (code: string) => void;
}

const KeyView = memo(function KeyView({
  slot,
  board,
  face,
  tone,
  isChar,
  down,
  shine,
  onPress,
  onRelease,
}: KeyViewProps) {
  const [held, setHeld] = useState(false);
  const release = () => {
    if (!held) return;
    setHeld(false);
    onRelease?.(slot.code);
  };
  return (
    <div
      role="button"
      tabIndex={-1}
      aria-label={face.main || slot.code}
      data-code={slot.code}
      data-tone={tone}
      data-char={isChar || undefined}
      data-dual={!!face.shift || undefined}
      data-down={down || held || undefined}
      data-enter={slot.enter || undefined}
      className="vk-key absolute select-none"
      style={
        {
          "--u": `calc(100cqw / ${board.width})`,
          "--vk-row": Math.round(slot.y),
          "--vk-jx": variance(slot.code, 11),
          "--vk-jy": variance(slot.code, 23),
          "--vk-jr": variance(slot.code, 37),
          "--vk-wear": Math.abs(variance(slot.code, 53)),
          "--vk-shine": shine,
          padding: "calc(var(--u) * var(--vk-gap, 0.04))",
          left: `${(slot.x / board.width) * 100}%`,
          top: `${(slot.y / board.height) * 100}%`,
          width: `${(slot.w / board.width) * 100}%`,
          height: `${(slot.h / board.height) * 100}%`,
          fontSize: `calc(var(--u) * ${isChar ? 0.4 : 0.24})`,
        } as CSSProperties
      }
      onPointerDown={e => {
        e.preventDefault();
        e.stopPropagation();
        e.currentTarget.setPointerCapture(e.pointerId);
        setHeld(true);
        onPress?.(slot.code);
      }}
      onPointerUp={release}
      onPointerCancel={release}
    >
      <div
        className={cx(
          "vk-cap relative h-full w-full cursor-pointer rounded-md font-display leading-none text-ink transition-colors duration-75",
          down
            ? "bg-accent/20 dark:bg-accent/40"
            : isChar || slot.code === "Space"
              ? "bg-surface-strong/55 hover:bg-surface-strong dark:bg-surface"
              : "bg-surface-strong hover:brightness-95 dark:hover:brightness-125",
        )}
      >
        <div className="vk-top absolute inset-0 flex items-center justify-center">
          {shine > 0 && <span className="vk-shine" />}
          {face.shift && (
            <span className="vk-shift absolute top-[12%] left-[14%] text-[70%] text-ink-subtle">
              {face.shift}
            </span>
          )}
          <span
            className={cx("vk-main truncate px-[4%]", {
              "vk-dead text-amber-600 dark:text-amber-400": face.dead,
              "absolute bottom-[14%] left-[14%]": !!face.shift,
            })}
          >
            {face.main}
          </span>
          {face.altGr && (
            <span className="vk-altgr absolute right-[12%] bottom-[12%] text-[70%] text-accent-ink">
              {face.altGr}
            </span>
          )}
        </div>
      </div>
    </div>
  );
});

function BoardView({
  board,
  theme,
  layout,
  layer,
  capsLock,
  downKeys,
  onPress,
  onRelease,
  className,
}: BoardViewProps) {
  const presses = useKeyWearStore(state => state.presses);
  const faces = useMemo(
    () =>
      board.keys.map(slot => {
        const face = theme.printed
          ? keyFace(layout, slot.code, 0, false, true)
          : keyFace(layout, slot.code, layer, capsLock);
        if (layout?.keys[slot.code] && slot.code !== "Space") return face;
        const code = face.main === "AltGr" ? "AltGr" : slot.code;
        const label = (slot.w < 2 ? theme.narrowLabels[code] : undefined) ?? theme.labels[code];
        return label === undefined ? face : { ...face, main: label };
      }),
    [board, theme, layout, layer, capsLock],
  );
  return (
    <div
      className={cx("vk-board @container relative", className)}
      style={{ aspectRatio: `${board.width} / ${board.height}` }}
      data-testid="virtual-keyboard-board"
    >
      {board.keys.map((slot, i) => {
        const isChar = !!layout?.keys[slot.code] && slot.code !== "Space";
        return (
          <KeyView
            key={slot.code}
            slot={slot}
            board={board}
            face={faces[i]}
            tone={theme.tone(slot.code, isChar)}
            isChar={isChar}
            down={downKeys.has(slot.code)}
            shine={theme.printed ? shineOf(presses[slot.code]) : 0}
            onPress={onPress}
            onRelease={onRelease}
          />
        );
      })}
    </div>
  );
}

interface KeyboardCaseProps extends Omit<
  BoardViewProps,
  "board" | "theme" | "className" | "onRelease"
> {
  themeId: string;
  sound: boolean;
  locks?: { num: boolean; caps: boolean; scroll: boolean };
  power?: boolean;
}

export function KeyboardCase({
  themeId,
  sound,
  locks,
  power = true,
  onPress,
  downKeys,
  ...rest
}: KeyboardCaseProps) {
  const theme = keyboardTheme(themeId);
  const keySound = sound ? theme.sound : undefined;
  const [typedKeys, setTypedKeys] = useState(noKeys);
  useEffect(() => {
    if (keySound) prepareKeySound(keySound);
  }, [keySound]);
  const counted = useRef(downKeys);
  useEffect(() => {
    const before = counted.current;
    counted.current = downKeys;
    try {
      for (const code of downKeys) if (!before.has(code)) useKeyWearStore.getState().press(code);
    } catch {
      return;
    }
  }, [downKeys]);
  useEffect(() => {
    const typed = new Set<string>();
    const heard = new Set<string>();
    const show = () => setTypedKeys(new Set(typed));
    const down = (e: KeyboardEvent) => {
      const code = eventKeyCode(e);
      const typingField = isTypingField(e.target);
      if (e.repeat || heard.has(code) || (isEditableTarget(e.target) && !typingField)) return;
      heard.add(code);
      if (!typingField) typed.add(code);
      show();
      if (keySound) playKeySound(keySound, "down", code);
    };
    const up = (e: KeyboardEvent) => {
      const code = eventKeyCode(e);
      if (!heard.has(code)) return;
      if (code.startsWith("Meta")) {
        heard.clear();
        typed.clear();
      }
      heard.delete(code);
      typed.delete(code);
      show();
      if (keySound) playKeySound(keySound, "up", code);
    };
    const clear = () => {
      heard.clear();
      typed.clear();
      show();
    };
    window.addEventListener("keydown", down);
    window.addEventListener("keyup", up);
    window.addEventListener("blur", clear);
    return () => {
      window.removeEventListener("keydown", down);
      window.removeEventListener("keyup", up);
      window.removeEventListener("blur", clear);
      setTypedKeys(noKeys);
    };
  }, [keySound]);
  const shownKeys = useMemo(
    () => (typedKeys.size ? new Set([...downKeys, ...typedKeys]) : downKeys),
    [downKeys, typedKeys],
  );
  const press = useCallback(
    (code: string) => {
      onPress?.(code);
      if (keySound) playKeySound(keySound, "down", code);
    },
    [keySound, onPress],
  );
  const release = useCallback(
    (code: string) => {
      if (keySound) playKeySound(keySound, "up", code);
    },
    [keySound],
  );
  const boardProps = { ...rest, downKeys: shownKeys, onPress: press, onRelease: release };
  const board = useMemo(
    () => mainBoard(boardProps.layout?.template ?? "ansi"),
    [boardProps.layout],
  );
  return (
    <div
      className="vk-case"
      data-vk-theme={theme.printed ? themeId : undefined}
      data-power={power || undefined}
    >
      <div className="vk-bezel hidden" aria-hidden="true">
        {theme.badge && <span className="vk-badge">{theme.badge}</span>}
        {theme.locks && (
          <div className="vk-locks">
            {(["num", "caps", "scroll"] as const).map(lock => (
              <span key={lock} className="vk-lock" data-on={locks?.[lock] || undefined}>
                {theme.locks?.[lock]}
              </span>
            ))}
          </div>
        )}
      </div>
      {theme.printed && <div className="vk-light" aria-hidden="true" />}
      <div className="vk-boards flex flex-col items-end gap-2 md:flex-row md:items-start">
        <BoardView
          board={board}
          theme={theme}
          className="w-full md:w-auto md:flex-[15]"
          {...boardProps}
        />
        <BoardView
          board={navigationBoard}
          theme={theme}
          className="w-1/3 md:w-auto md:flex-[3]"
          {...boardProps}
        />
      </div>
    </div>
  );
}

const artBoard: Board = {
  width: 3.75,
  height: 2,
  keys: [
    { code: "Tab", x: 0, y: 0, w: 1.5, h: 1 },
    { code: "KeyQ", x: 1.5, y: 0, w: 1, h: 1 },
    { code: "KeyW", x: 2.5, y: 0, w: 1, h: 1 },
    { code: "CapsLock", x: 0, y: 1, w: 1.75, h: 1 },
    { code: "KeyA", x: 1.75, y: 1, w: 1, h: 1 },
    { code: "KeyS", x: 2.75, y: 1, w: 1, h: 1 },
  ],
};

export function KeyboardThemeArt({ themeId }: { themeId: string }) {
  const theme = keyboardTheme(themeId);
  const layout = useKeyboardLayout();
  return (
    <span
      aria-hidden="true"
      className="vk-art pointer-events-none block h-[250%] w-[250%] origin-top-left scale-40"
      data-vk-theme={theme.printed ? themeId : undefined}
      data-power
    >
      <BoardView
        board={artBoard}
        theme={theme}
        layout={layout}
        layer={0}
        capsLock={false}
        downKeys={noKeys}
        className="w-full"
      />
    </span>
  );
}

function KeyboardWrapper() {
  const keyboardRef = useRef<HTMLDivElement>(null);
  const { isAttachedVirtualKeyboardVisible, setAttachedVirtualKeyboardVisibility } = useUiStore();
  const isVirtualKeyboardEnabled = useHidStore(state => state.isVirtualKeyboardEnabled);
  const setVirtualKeyboardEnabled = useHidStore(state => state.setVirtualKeyboardEnabled);
  const keyboardLedState = useHidStore(state => state.keyboardLedState);
  const keysDownState = useHidStore(state =>
    state.isVirtualKeyboardEnabled ? state.keysDownState : null,
  );
  const { handleKeyPress, executeMacro, typeText } = useKeyboard();
  const themeId = useSettingsStore(state => state.keyboardTheme);
  const power = useTargetPower(isVirtualKeyboardEnabled);
  const sound = useSettingsStore(state => state.keyboardSound);
  const setSound = useSettingsStore(state => state.setKeyboardSound);
  const layout = useKeyboardLayout();
  const isPhone = usePhoneLayout();
  const detached = !isAttachedVirtualKeyboardVisible;

  const [isDragging, setIsDragging] = useState(false);
  const [position, setPosition] = useState({ x: 0, y: 0 });
  const [newPosition, setNewPosition] = useState({ x: 0, y: 0 });

  const layer = useMemo(() => {
    const { isShiftActive, isAltGrActive } = decodeModifiers(keysDownState?.modifier ?? 0);
    const altGr = isAltGrActive && !!layout && hasAltGr(layout);
    return (isShiftActive ? 1 : 0) + (altGr ? 2 : 0);
  }, [keysDownState, layout]);

  const downKeys = useMemo(
    () => (keysDownState ? new Set(downKeyNames(keysDownState)) : noKeys),
    [keysDownState],
  );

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
              "flex h-11 items-center gap-x-3",
              detached && "cursor-grab active:cursor-grabbing",
            )}
          >
            <h2 className="sr-only">{m.virtual_keyboard_header()}</h2>
            <div className="flex min-w-0 flex-1">
              <MacroStrip executeMacro={executeMacro} />
            </div>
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
              {keyboardTheme(themeId).sound && (
                <Button
                  size="XS"
                  theme="blank"
                  LeadingIcon={sound ? VolumeLoudIcon : VolumeCrossIcon}
                  aria-label={m.virtual_keyboard_key_sounds()}
                  aria-pressed={sound}
                  onClick={() => setSound(!sound)}
                />
              )}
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

          <KeyboardCase
            themeId={themeId}
            sound={sound}
            layout={layout}
            layer={layer}
            capsLock={keyboardLedState.caps_lock}
            downKeys={downKeys}
            onPress={onPress}
            locks={{
              num: keyboardLedState.num_lock,
              caps: keyboardLedState.caps_lock,
              scroll: keyboardLedState.scroll_lock,
            }}
            power={power}
          />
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
