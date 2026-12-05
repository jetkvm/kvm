import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ChevronDownIcon } from "@heroicons/react/16/solid";
import { LuKeyboard, LuKeyboardOff } from "react-icons/lu";

import { cx } from "@/cva.config";
import { useHidStore, useMacrosStore } from "@hooks/stores";
import type useKeyboard from "@hooks/useKeyboard";
import ScrollFade from "@components/ScrollFade";
import { combinations, keyFace, phoneFunctionKeys } from "@components/virtualKeyboardTemplates";
import { textToStrokes, type KeyboardLayout, type KeyStroke } from "@/keyboardLayouts";
import { keys, latchingKeys, modifiers } from "@/keyboardMappings";
import { m } from "@localizations/messages.js";

type Keyboard = ReturnType<typeof useKeyboard>;

export const phoneKeyboardInputId = "virtual-keyboard-phone-input";

const sentinel = " ".repeat(8);
const strokeGapMs = 12;

const barKeys = [
  "Escape",
  "Tab",
  "ControlLeft",
  "AltLeft",
  "ShiftLeft",
  "MetaLeft",
  "ArrowLeft",
  "ArrowUp",
  "ArrowDown",
  "ArrowRight",
];

const phoneLabels: Record<string, string> = {
  AltLeft: "Alt",
  CapsLock: "Caps",
  ContextMenu: "Menu",
  ControlLeft: "Ctrl",
  Delete: "Del",
  Escape: "Esc",
  Insert: "Ins",
  KatakanaHiragana: "かな",
  MetaLeft: "Meta",
  MetaRight: "Meta",
  PrintScreen: "PrtSc",
  ScrollLock: "ScrLk",
  ShiftLeft: "Shift",
  Tab: "Tab",
};

const keyHeight = "h-10 [@media(max-height:500px)]:h-8";

interface PhoneKeyboardProps {
  visible: boolean;
  layout: KeyboardLayout | null;
  downKeys: Set<string>;
  handleKeyPress: Keyboard["handleKeyPress"];
  executeMacro: Keyboard["executeMacro"];
  onHide: () => void;
}

interface PhoneKeyProps {
  label: string;
  code?: string;
  down?: boolean;
  locked?: boolean;
  small?: boolean;
  icon?: React.ReactNode;
  className?: string;
  onPress?: () => void;
  onClick?: () => void;
}

function PhoneKey({
  label,
  code,
  down,
  locked,
  small,
  icon,
  className,
  onPress,
  onClick,
}: PhoneKeyProps) {
  return (
    <div
      role="button"
      tabIndex={-1}
      aria-label={label || code}
      aria-pressed={down}
      data-code={code}
      className={cx("h-full touch-manipulation p-[2.5px] select-none", className)}
      onPointerDown={e => {
        e.preventDefault();
        e.stopPropagation();
        if ("vibrate" in navigator) navigator.vibrate(8);
        onPress?.();
      }}
      onClick={onClick}
    >
      <div
        className={cx(
          "flex h-full w-full items-center justify-center rounded-md px-1.5 font-display leading-none",
          "shadow-[0_1px_0_rgba(15,23,42,0.35)] transition-colors duration-75 active:brightness-90",
          small ? "text-[11px] leading-tight" : "text-[13px]",
          down
            ? "bg-blue-500 text-white dark:bg-blue-600"
            : "bg-white text-slate-800 dark:bg-slate-700 dark:text-slate-100",
          { "ring-2 ring-blue-300 ring-inset": locked },
        )}
      >
        {icon ?? <span className="text-center whitespace-nowrap">{label}</span>}
      </div>
    </div>
  );
}

function useVisualViewportHeight(active: boolean) {
  useEffect(() => {
    const viewport = window.visualViewport;
    if (!active || !viewport) return;
    const fit = () => {
      document.body.style.height = `${viewport.height}px`;
      window.scrollTo(0, 0);
    };
    fit();
    viewport.addEventListener("resize", fit);
    viewport.addEventListener("scroll", fit);
    return () => {
      viewport.removeEventListener("resize", fit);
      viewport.removeEventListener("scroll", fit);
      document.body.style.height = "";
    };
  }, [active]);
}

interface MirrorChar {
  char: string;
  typed: boolean;
}

const sentinelMirror = (): MirrorChar[] => Array.from(sentinel, char => ({ char, typed: true }));

const wait = (ms: number) => new Promise<void>(resolve => setTimeout(resolve, ms));

export default function PhoneKeyboard({
  visible,
  layout,
  downKeys,
  handleKeyPress,
  executeMacro,
  onHide,
}: PhoneKeyboardProps) {
  const { macros } = useMacrosStore();
  const setVirtualKeyboardEnabled = useHidStore(state => state.setVirtualKeyboardEnabled);
  const [panel, setPanel] = useState<"none" | "functions">("none");
  const [typing, setTyping] = useState(false);
  const [oneShot, setOneShot] = useState<Set<string>>(new Set());
  const [locked, setLocked] = useState<Set<string>>(new Set());
  const [skipped, setSkipped] = useState<string | null>(null);

  const input = useRef<HTMLTextAreaElement>(null);
  const barScroll = useRef<HTMLDivElement>(null);
  const mirror = useRef<MirrorChar[]>(sentinelMirror());
  const composing = useRef(false);
  const queue = useRef<Promise<void>>(Promise.resolve());
  const oneShotRef = useRef(oneShot);
  const lastTap = useRef(new Map<string, number>());
  const skippedTimer = useRef<ReturnType<typeof setTimeout>>(undefined);

  const template = layout?.template ?? "ansi";
  const functionKeys = useMemo(() => phoneFunctionKeys(template), [template]);

  useVisualViewportHeight(typing);

  const setOneShotKeys = useCallback((next: Set<string>) => {
    oneShotRef.current = next;
    setOneShot(next);
  }, []);

  const enqueue = useCallback((task: () => Promise<void> | void) => {
    queue.current = queue.current.then(task).catch(() => undefined);
  }, []);

  const sendStroke = useCallback(
    (stroke: KeyStroke) =>
      enqueue(async () => {
        const key = keys[stroke.key as keyof typeof keys];
        const held = (stroke.modifiers ?? []).map(name => keys[name as keyof typeof keys]);
        for (const modifier of held) void handleKeyPress(modifier, true);
        void handleKeyPress(key, true);
        await wait(strokeGapMs);
        void handleKeyPress(key, false);
        for (const modifier of held.reverse()) void handleKeyPress(modifier, false);
        await wait(strokeGapMs);
      }),
    [enqueue, handleKeyPress],
  );

  const releaseOneShot = useCallback(() => {
    const released = [...oneShotRef.current];
    if (released.length === 0) return;
    setOneShotKeys(new Set());
    enqueue(() => {
      for (const modifier of released) {
        void handleKeyPress(keys[modifier as keyof typeof keys], false);
      }
    });
  }, [enqueue, handleKeyPress, setOneShotKeys]);

  const toggleModifier = useCallback(
    (code: string) => {
      const hid = keys[code as keyof typeof keys];
      const now = Date.now();
      const pending = oneShotRef.current.has(code);
      if (!pending && !locked.has(code)) {
        setOneShotKeys(new Set(oneShotRef.current).add(code));
        lastTap.current.set(code, now);
        enqueue(() => void handleKeyPress(hid, true));
        return;
      }
      const rest = new Set(oneShotRef.current);
      rest.delete(code);
      setOneShotKeys(rest);
      if (pending && now - (lastTap.current.get(code) ?? 0) < 400) {
        setLocked(current => new Set(current).add(code));
        return;
      }
      setLocked(current => {
        const next = new Set(current);
        next.delete(code);
        return next;
      });
      enqueue(() => void handleKeyPress(hid, false));
    },
    [enqueue, handleKeyPress, locked, setOneShotKeys],
  );

  const pressKey = useCallback(
    (code: string) => {
      if (code in modifiers) return toggleModifier(code);
      if (latchingKeys.includes(code)) {
        const hid = keys[code as keyof typeof keys];
        enqueue(async () => {
          void handleKeyPress(hid, true);
          await wait(100);
          void handleKeyPress(hid, false);
        });
        return;
      }
      sendStroke({ key: code });
      releaseOneShot();
    },
    [enqueue, handleKeyPress, releaseOneShot, sendStroke, toggleModifier],
  );

  const showSkipped = useCallback((chars: string) => {
    setSkipped(chars);
    clearTimeout(skippedTimer.current);
    skippedTimer.current = setTimeout(() => setSkipped(null), 2500);
  }, []);

  const syncInput = useCallback(() => {
    const field = input.current;
    if (!field) return;
    const next = Array.from(field.value);
    const previous = mirror.current;
    let common = 0;
    while (
      common < previous.length &&
      common < next.length &&
      previous[common].char === next[common]
    ) {
      common++;
    }

    const removed = previous.slice(common).filter(char => char.typed).length;
    for (let i = 0; i < removed; i++) sendStroke({ key: "Backspace" });

    const added: MirrorChar[] = [];
    const missing: string[] = [];
    for (const char of next.slice(common)) {
      const strokes = layout ? textToStrokes(layout, char).strokes : [];
      strokes.forEach(sendStroke);
      if (strokes.length === 0) missing.push(char);
      added.push({ char, typed: strokes.length > 0 });
    }
    if (missing.length) showSkipped(missing.join(""));
    if (removed > 0 || added.some(char => char.typed)) releaseOneShot();

    mirror.current = [...previous.slice(0, common), ...added];
    if (!composing.current) {
      field.value = sentinel;
      mirror.current = sentinelMirror();
    }
  }, [layout, releaseOneShot, sendStroke, showSkipped]);

  const openKeyboard = useCallback(() => {
    setPanel("none");
    input.current?.focus({ preventScroll: true });
  }, []);

  useEffect(() => {
    if (!visible) input.current?.blur();
  }, [visible]);

  useEffect(() => () => clearTimeout(skippedTimer.current), []);

  const label = (code: string) => phoneLabels[code] ?? keyFace(layout, code, 0, false).main;

  const textField = (
    <textarea
      ref={input}
      id={phoneKeyboardInputId}
      aria-label={m.virtual_keyboard_header()}
      data-testid="virtual-keyboard-phone-input"
      className="pointer-events-none absolute top-0 left-0 h-px w-px resize-none text-base opacity-0"
      rows={1}
      autoComplete="off"
      autoCorrect="off"
      autoCapitalize="off"
      spellCheck={false}
      enterKeyHint="enter"
      defaultValue={sentinel}
      onFocus={e => {
        e.currentTarget.value = sentinel;
        e.currentTarget.setSelectionRange(sentinel.length, sentinel.length);
        mirror.current = sentinelMirror();
        setTyping(true);
        setVirtualKeyboardEnabled(true);
      }}
      onBlur={() => setTyping(false)}
      onKeyDown={e => e.stopPropagation()}
      onKeyUp={e => e.stopPropagation()}
      onCompositionStart={() => {
        composing.current = true;
      }}
      onCompositionEnd={() => {
        composing.current = false;
        syncInput();
      }}
      onInput={syncInput}
    />
  );

  if (!visible) return <div className="relative">{textField}</div>;

  return (
    <div
      className="relative bg-slate-200 px-1 pt-1 pb-[max(4px,env(safe-area-inset-bottom))] dark:bg-slate-900"
      data-testid="virtual-keyboard-phone"
    >
      {textField}

      {skipped && (
        <div
          data-testid="virtual-keyboard-phone-skipped"
          className="pointer-events-none absolute inset-x-1 top-1 z-10 flex h-10 items-center justify-center gap-1.5 rounded-md bg-amber-500 px-3 text-sm whitespace-nowrap text-white shadow-md [@media(max-height:500px)]:h-8"
        >
          <LuKeyboardOff className="h-4 w-4" />
          <span>{skipped}</span>
          <span className="opacity-80">· {layout?.name}</span>
        </div>
      )}

      <div className={cx("flex", keyHeight)}>
        <div className="relative flex min-w-0 flex-1">
          <div
            ref={barScroll}
            className="flex min-w-0 flex-1 overflow-x-auto [scrollbar-width:none]"
          >
            <PhoneKey
              code="Keyboard"
              label={m.virtual_keyboard_header()}
              className="w-12 shrink-0"
              down={typing}
              icon={<LuKeyboard className="h-5 w-5" />}
              onClick={() => (typing ? input.current?.blur() : openKeyboard())}
            />
            {barKeys.map(code => (
              <PhoneKey
                key={code}
                code={code}
                label={label(code)}
                className="min-w-11 shrink-0"
                down={downKeys.has(code) || oneShot.has(code)}
                locked={locked.has(code)}
                onPress={() => pressKey(code)}
              />
            ))}
            <PhoneKey
              code="Fn"
              label="Fn"
              className="min-w-11 shrink-0"
              down={panel === "functions"}
              onPress={() => {
                if (panel === "functions") return setPanel("none");
                input.current?.blur();
                setPanel("functions");
              }}
            />
            {macros.map(macro => (
              <PhoneKey
                key={macro.id}
                label={macro.name}
                className="shrink-0"
                onPress={() => void executeMacro(macro.steps)}
              />
            ))}
          </div>
          <ScrollFade target={barScroll} className="from-slate-200 dark:from-slate-900" />
        </div>
        <PhoneKey
          label={m.hide()}
          className="w-11 shrink-0"
          icon={<ChevronDownIcon className="h-5 w-5" />}
          onPress={onHide}
        />
      </div>

      {panel === "functions" && (
        <div className="grid grid-cols-6 pt-1">
          {functionKeys.map(code => (
            <div key={code} className={keyHeight}>
              <PhoneKey
                code={code}
                label={label(code)}
                down={downKeys.has(code)}
                onPress={() => pressKey(code)}
              />
            </div>
          ))}
          {combinations.map(combination => (
            <div key={combination.label} className={cx("col-span-2", keyHeight)}>
              <PhoneKey
                label={combination.label
                  .replace("Delete", "Del")
                  .replace("Escape", "Esc")
                  .replace("Backspace", "⌫")
                  .replaceAll(" + ", " ")}
                small
                onPress={() => void executeMacro(combination.steps)}
              />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
