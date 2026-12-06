import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ChevronDownIcon } from "@heroicons/react/16/solid";
import {
  LuArrowDown,
  LuArrowLeft,
  LuArrowRight,
  LuArrowUp,
  LuKeyboard,
  LuKeyboardOff,
  LuMove,
} from "react-icons/lu";

import { cx } from "@/cva.config";
import { sleep } from "@/utils";
import { useHidStore, useMacrosStore } from "@hooks/stores";
import type useKeyboard from "@hooks/useKeyboard";
import ScrollFade from "@components/ScrollFade";
import { keyFace, phoneFunctionKeys } from "@components/virtualKeyboardTemplates";
import { type KeyboardLayout } from "@/keyboardLayouts";
import { keys, latchingKeys, modifiers } from "@/keyboardMappings";
import { m } from "@localizations/messages.js";

type Keyboard = ReturnType<typeof useKeyboard>;

export const phoneKeyboardInputId = "virtual-keyboard-phone-input";

const sentinel = " ".repeat(8);
const strokeGapMs = 12;

const barKeys = ["Escape", "Tab", "ControlLeft", "AltLeft", "ShiftLeft", "MetaLeft"];

const hapticId = "virtual-keyboard-phone-haptic";

function haptic() {
  if ("vibrate" in navigator) navigator.vibrate(8);
  else document.querySelector<HTMLLabelElement>(`label[for="${hapticId}"]`)?.click();
}

const dpadThreshold = 14;
const dpadRepeatDelayMs = 350;
const dpadRepeatMs = 90;

const dpadIcons: Record<string, React.ReactNode> = {
  ArrowUp: <LuArrowUp className="h-5 w-5" />,
  ArrowDown: <LuArrowDown className="h-5 w-5" />,
  ArrowLeft: <LuArrowLeft className="h-5 w-5" />,
  ArrowRight: <LuArrowRight className="h-5 w-5" />,
};

const phoneLabels: Record<string, string> = {
  AltLeft: "Alt",
  CapsLock: "Caps",
  ControlLeft: "Ctrl",
  Delete: "Del",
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
  layout: KeyboardLayout | null;
  downKeys: Set<string>;
  handleKeyPress: Keyboard["handleKeyPress"];
  executeMacro: Keyboard["executeMacro"];
  typeText: Keyboard["typeText"];
}

interface PhoneKeyProps {
  label: string;
  code?: string;
  down?: boolean;
  locked?: boolean;
  icon?: React.ReactNode;
  className?: string;
  onPress?: () => void;
  onClick?: () => void;
}

function PhoneKey({ label, code, down, locked, icon, className, onPress, onClick }: PhoneKeyProps) {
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
        haptic();
        onPress?.();
      }}
      onClick={onClick}
    >
      <div
        className={cx(
          "flex h-full w-full items-center justify-center rounded-md px-1.5 font-display leading-none",
          "shadow-[0_1px_0_rgba(15,23,42,0.35)] transition-colors duration-75 active:brightness-90",
          "text-[13px]",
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

function DPad({ onArrow }: { onArrow: (code: string) => void }) {
  const origin = useRef<{ x: number; y: number } | null>(null);
  const aimed = useRef<string | null>(null);
  const repeat = useRef<ReturnType<typeof setTimeout>>(undefined);
  const [active, setActive] = useState(false);
  const [direction, setDirection] = useState<string | null>(null);

  const aim = (next: string | null) => {
    if (next === aimed.current) return;
    aimed.current = next;
    setDirection(next);
    clearTimeout(repeat.current);
    if (!next) return;
    const fire = (delay: number) => {
      haptic();
      onArrow(next);
      repeat.current = setTimeout(() => fire(dpadRepeatMs), delay);
    };
    fire(dpadRepeatDelayMs);
  };

  const release = () => {
    origin.current = null;
    setActive(false);
    aim(null);
  };

  useEffect(() => () => clearTimeout(repeat.current), []);

  return (
    <div
      role="button"
      tabIndex={-1}
      aria-label={m.virtual_keyboard_arrow_keys()}
      data-testid="virtual-keyboard-phone-dpad"
      className="h-full w-12 shrink-0 touch-none p-[2.5px] select-none"
      onPointerDown={e => {
        e.preventDefault();
        e.stopPropagation();
        e.currentTarget.setPointerCapture(e.pointerId);
        origin.current = { x: e.clientX, y: e.clientY };
        setActive(true);
        haptic();
      }}
      onPointerMove={e => {
        if (!origin.current) return;
        const dx = e.clientX - origin.current.x;
        const dy = e.clientY - origin.current.y;
        if (Math.max(Math.abs(dx), Math.abs(dy)) < dpadThreshold) return aim(null);
        if (Math.abs(dx) > Math.abs(dy)) aim(dx > 0 ? "ArrowRight" : "ArrowLeft");
        else aim(dy > 0 ? "ArrowDown" : "ArrowUp");
      }}
      onPointerUp={release}
      onPointerCancel={release}
    >
      <div
        className={cx(
          "flex h-full w-full items-center justify-center rounded-md",
          "shadow-[0_1px_0_rgba(15,23,42,0.35)] transition-colors duration-75",
          active
            ? "bg-blue-500 text-white dark:bg-blue-600"
            : "bg-white text-slate-800 dark:bg-slate-700 dark:text-slate-100",
        )}
      >
        {(direction && dpadIcons[direction]) ?? <LuMove className="h-5 w-5" />}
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

export default function PhoneKeyboard({
  layout,
  downKeys,
  handleKeyPress,
  executeMacro,
  typeText,
}: PhoneKeyboardProps) {
  const { macros } = useMacrosStore();
  const visible = useHidStore(state => state.isVirtualKeyboardEnabled);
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

  const tap = useCallback(
    (code: string, holdMs: number) =>
      enqueue(async () => {
        const key = keys[code as keyof typeof keys];
        void handleKeyPress(key, true);
        await sleep(holdMs);
        void handleKeyPress(key, false);
        await sleep(strokeGapMs);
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
      if (latchingKeys.includes(code)) return tap(code, 100);
      tap(code, strokeGapMs);
      releaseOneShot();
    },
    [releaseOneShot, tap, toggleModifier],
  );

  const showSkipped = useCallback((chars: string) => {
    setSkipped(chars);
    clearTimeout(skippedTimer.current);
    skippedTimer.current = setTimeout(() => setSkipped(null), 2500);
  }, []);

  const sendText = useCallback(
    (text: string) =>
      enqueue(() =>
        typeText(text).catch(() => {
          mirror.current = sentinelMirror();
          if (input.current) input.current.value = sentinel;
          showSkipped(text.replaceAll("\b", ""));
        }),
      ),
    [enqueue, showSkipped, typeText],
  );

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
    let text = "\b".repeat(removed);
    const added: MirrorChar[] = [];
    const missing: string[] = [];
    for (const char of next.slice(common)) {
      const typed = Boolean(layout?.chars[char]);
      if (typed) text += char;
      else missing.push(char);
      added.push({ char, typed });
    }
    if (missing.length) showSkipped(missing.join(""));
    if (text) {
      const first = oneShotRef.current.size > 0 ? Array.from(text)[0] : text;
      const rest = text.slice(first.length);
      sendText(first);
      releaseOneShot();
      if (rest) sendText(rest);
    }

    mirror.current = [...previous.slice(0, common), ...added];
    if (!composing.current) {
      field.value = sentinel;
      mirror.current = sentinelMirror();
    }
  }, [layout, releaseOneShot, sendText, showSkipped]);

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
      <label
        htmlFor={hapticId}
        className="pointer-events-none absolute h-px w-px overflow-hidden opacity-0"
      >
        <input id={hapticId} type="checkbox" tabIndex={-1} {...{ switch: "" }} />
      </label>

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
            <PhoneKey
              label={m.hide()}
              className="w-11 shrink-0"
              icon={<ChevronDownIcon className="h-5 w-5" />}
              onPress={() => setVirtualKeyboardEnabled(false)}
            />
          </div>
          <ScrollFade target={barScroll} className="from-slate-200 dark:from-slate-900" />
        </div>
        <DPad onArrow={pressKey} />
        <PhoneKey
          code="Keyboard"
          label={m.virtual_keyboard_header()}
          className="w-12 shrink-0"
          down={typing}
          icon={<LuKeyboard className="h-5 w-5" />}
          onClick={() => (typing ? input.current?.blur() : openKeyboard())}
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
        </div>
      )}
    </div>
  );
}
