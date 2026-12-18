import { ArrowDownIcon } from "@phosphor-icons/react/ArrowDown";
import { ArrowLeftIcon } from "@phosphor-icons/react/ArrowLeft";
import { ArrowLineDownIcon } from "@phosphor-icons/react/ArrowLineDown";
import { ArrowRightIcon } from "@phosphor-icons/react/ArrowRight";
import { ArrowsOutCardinalIcon } from "@phosphor-icons/react/ArrowsOutCardinal";
import { ArrowUpIcon } from "@phosphor-icons/react/ArrowUp";
import { PlusIcon } from "@phosphor-icons/react/Plus";
import { CommandIcon } from "@solar-icons/react/linear/command";
import { KeyboardIcon } from "@solar-icons/react/linear/keyboard";
import {
  ReactNode,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";

import { cx } from "@/cva.config";
import { type KeyboardLayout } from "@/keyboardLayouts";
import { keys, latchingKeys, modifiers } from "@/keyboardMappings";
import { sleep } from "@/utils";
import ScrollFade from "@components/ScrollFade";
import { keyFace, phoneFunctionKeys } from "@components/virtualKeyboardTemplates";
import { useHidStore, useMacrosStore } from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import type useKeyboard from "@hooks/useKeyboard";
import useTextCapture, { sentinel } from "@hooks/useTextCapture";
import { m } from "@localizations/messages.js";

type Keyboard = ReturnType<typeof useKeyboard>;

const strokeGapMs = 12;

const barKeys = ["Escape", "Tab", "ControlLeft", "AltLeft", "ShiftLeft", "MetaLeft"];

export function haptic() {
  if ("vibrate" in navigator && navigator.userActivation?.hasBeenActive !== false)
    navigator.vibrate(8);
}

export const tapSlop = 10;

const keyTone = (on: boolean | undefined) =>
  on ? "bg-accent text-white" : "bg-surface-strong text-ink";

function useTouchTap(native: boolean, action?: () => void) {
  const pending = useRef<(() => void) | null>(null);
  const take = () => {
    const action = pending.current;
    pending.current = null;
    action?.();
  };
  return {
    run: (e: React.PointerEvent, action: () => void) => {
      if (e.pointerType === "touch") pending.current = action;
      else action();
    },
    onTouchEnd: (e: React.TouchEvent) => {
      if (native) return;
      e.preventDefault();
      take();
    },
    onMouseDown: (e: React.MouseEvent) => e.preventDefault(),
    onClick: (e: React.MouseEvent) => {
      if (e.detail === 0) action?.();
      else if (native) take();
    },
  };
}

const dpadThreshold = 14;
const dpadHoldMs = 150;
const dpadRepeatDelayMs = 350;
const dpadRepeatMs = 90;

const dpadIcons: Record<string, React.ReactNode> = {
  ArrowUp: <ArrowUpIcon className="h-5 w-5" />,
  ArrowDown: <ArrowDownIcon className="h-5 w-5" />,
  ArrowLeft: <ArrowLeftIcon className="h-5 w-5" />,
  ArrowRight: <ArrowRightIcon className="h-5 w-5" />,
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
  native?: boolean;
  row?: boolean;
  expanded?: boolean;
  onPress: () => void;
}

export function PhoneKey({
  label,
  code,
  down,
  locked,
  icon,
  className,
  native,
  row,
  expanded,
  onPress,
}: PhoneKeyProps) {
  const start = useRef<{ x: number; y: number } | null>(null);
  const press = () => {
    haptic();
    onPress();
  };
  const touchTap = useTouchTap(Boolean(native), press);
  return (
    <div
      role={row ? "menuitem" : "button"}
      aria-label={label || code}
      aria-pressed={row ? undefined : down}
      aria-haspopup={expanded === undefined ? undefined : "menu"}
      aria-expanded={expanded}
      data-code={code}
      className={cx(
        "h-full touch-manipulation select-none [&_*]:pointer-events-none",
        !row && "p-[2.5px]",
        className,
      )}
      onPointerDown={e => {
        e.preventDefault();
        e.stopPropagation();
        start.current = { x: e.clientX, y: e.clientY };
      }}
      onPointerCancel={() => {
        start.current = null;
      }}
      onPointerUp={e => {
        const from = start.current;
        start.current = null;
        if (!from || Math.hypot(e.clientX - from.x, e.clientY - from.y) > tapSlop) return;
        touchTap.run(e, press);
      }}
      onTouchEnd={touchTap.onTouchEnd}
      onMouseDown={touchTap.onMouseDown}
      onClick={touchTap.onClick}
    >
      {row ? (
        <div className="flex h-full w-full items-center gap-x-2 rounded-md px-2.5 text-[13px] leading-none font-medium text-ink transition-colors duration-75 active:bg-surface-strong">
          {icon}
          <span className="truncate">{label}</span>
        </div>
      ) : (
        <div
          className={cx(
            "flex h-full w-full items-center justify-center rounded-lg px-2 font-display leading-none",
            "transition-colors duration-75 active:brightness-90",
            "text-[13px]",
            keyTone(down),
            { "ring-2 ring-white/60 ring-inset": locked },
          )}
        >
          {icon ?? <span className="text-center whitespace-nowrap">{label}</span>}
        </div>
      )}
    </div>
  );
}

function useDPad(onArrow: (code: string) => void, onTap?: () => void) {
  const onArrowRef = useRef(onArrow);
  onArrowRef.current = onArrow;
  const origin = useRef<{ x: number; y: number } | null>(null);
  const aimed = useRef<string | null>(null);
  const repeat = useRef<ReturnType<typeof setTimeout>>(undefined);
  const hold = useRef<ReturnType<typeof setTimeout>>(undefined);
  const [active, setActive] = useState(false);
  const [direction, setDirection] = useState<string | null>(null);
  const touchTap = useTouchTap(Boolean(onTap), onTap);

  const aim = (next: string | null) => {
    if (next === aimed.current) return;
    aimed.current = next;
    setDirection(next);
    clearTimeout(repeat.current);
    if (!next) return;
    const fire = (delay: number) => {
      haptic();
      onArrowRef.current(next);
      repeat.current = setTimeout(() => fire(dpadRepeatMs), delay);
    };
    fire(dpadRepeatDelayMs);
  };

  const release = () => {
    clearTimeout(hold.current);
    origin.current = null;
    setActive(false);
    aim(null);
  };

  useEffect(
    () => () => {
      clearTimeout(repeat.current);
      clearTimeout(hold.current);
    },
    [],
  );

  const handlers = {
    onPointerDown: (e: React.PointerEvent<HTMLElement>) => {
      e.preventDefault();
      e.stopPropagation();
      e.currentTarget.setPointerCapture(e.pointerId);
      origin.current = { x: e.clientX, y: e.clientY };
      const activate = () => {
        setActive(true);
        haptic();
      };
      if (onTap) hold.current = setTimeout(activate, dpadHoldMs);
      else activate();
    },
    onPointerMove: (e: React.PointerEvent<HTMLElement>) => {
      if (!origin.current) return;
      const dx = e.clientX - origin.current.x;
      const dy = e.clientY - origin.current.y;
      const far = Math.max(Math.abs(dx), Math.abs(dy)) >= dpadThreshold;
      if (!far) return active ? aim(null) : undefined;
      if (!active) {
        clearTimeout(hold.current);
        setActive(true);
      }
      if (Math.abs(dx) > Math.abs(dy)) aim(dx > 0 ? "ArrowRight" : "ArrowLeft");
      else aim(dy > 0 ? "ArrowDown" : "ArrowUp");
    },
    onPointerUp: (e: React.PointerEvent<HTMLElement>) => {
      const tapped = origin.current !== null && !active && aimed.current === null;
      release();
      if (tapped && onTap) touchTap.run(e, onTap);
    },
    onPointerCancel: release,
    onTouchEnd: touchTap.onTouchEnd,
    onMouseDown: touchTap.onMouseDown,
    onClick: touchTap.onClick,
  };

  return { active, direction, handlers };
}

export function KeyBar({
  className,
  onArrow,
  leading,
  trailing,
  children,
}: {
  className?: string;
  onArrow: (code: string) => void;
  leading?: ReactNode;
  trailing?: ReactNode;
  children: ReactNode;
}) {
  const scroll = useRef<HTMLDivElement>(null);
  return (
    <div className={cx("flex", className)}>
      {leading}
      <div className="relative flex min-w-0 flex-1">
        <div ref={scroll} className="flex min-w-0 flex-1 overflow-x-auto [scrollbar-width:none]">
          {children}
        </div>
        <ScrollFade target={scroll} className="from-column" />
      </div>
      <DPad onArrow={onArrow} />
      {trailing}
    </div>
  );
}

function DPad({ onArrow }: { onArrow: (code: string) => void }) {
  const { active, direction, handlers } = useDPad(onArrow);
  return (
    <div
      role="button"
      aria-label={m.virtual_keyboard_arrow_keys()}
      data-testid="virtual-keyboard-phone-dpad"
      className="h-full w-12 shrink-0 touch-none p-[2.5px] select-none [&_*]:pointer-events-none"
      {...handlers}
    >
      <div
        className={cx(
          "flex h-full w-full items-center justify-center rounded-lg transition-colors duration-75",
          keyTone(active),
        )}
      >
        {(direction && dpadIcons[direction]) ?? <ArrowsOutCardinalIcon className="h-5 w-5" />}
      </div>
    </div>
  );
}

function CornerButton({ onArrow, onTap }: { onArrow: (code: string) => void; onTap: () => void }) {
  const { active, direction, handlers } = useDPad(onArrow, onTap);
  return (
    <div
      role="button"
      aria-label={m.action_bar_virtual_keyboard()}
      data-testid="virtual-keyboard-phone-open"
      className={cx(
        "absolute right-3 bottom-3 z-20 flex size-12 touch-none items-center justify-center rounded-xl select-none [&_*]:pointer-events-none",
        "shadow-panel transition-colors duration-75",
        active ? "bg-accent text-white" : "bg-column text-ink",
      )}
      {...handlers}
    >
      {active ? (
        ((direction && dpadIcons[direction]) ?? <ArrowsOutCardinalIcon className="h-5 w-5" />)
      ) : (
        <KeyboardIcon className="size-[22px]" />
      )}
    </div>
  );
}

const keyboardMinHeight = 100;

function useKeyboardViewport(active: boolean) {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const viewport = window.visualViewport;
    if (!active || !viewport) return;
    let width = viewport.width;
    let height = viewport.height;
    const fit = () => {
      const up = viewport.height < window.innerHeight - keyboardMinHeight;
      if (!up || viewport.width !== width) {
        width = viewport.width;
        height = viewport.height;
      }
      if (viewport.height >= keyboardMinHeight) height = Math.min(height, viewport.height);
      setShown(up);
      document.body.style.height = `${height}px`;
      window.scrollTo(0, 0);
    };
    fit();
    viewport.addEventListener("resize", fit);
    viewport.addEventListener("scroll", fit);
    return () => {
      viewport.removeEventListener("resize", fit);
      viewport.removeEventListener("scroll", fit);
      document.body.style.height = "";
      setShown(false);
    };
  }, [active]);
  return shown;
}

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
  const [macroMenu, setMacroMenu] = useState(false);
  const [macroMenuHeight, setMacroMenuHeight] = useState(212);
  const root = useRef<HTMLDivElement>(null);
  const { navigateTo } = useDeviceUiNavigation();
  const [typing, setTyping] = useState(false);
  const [oneShot, setOneShot] = useState<Set<string>>(new Set());
  const [locked, setLocked] = useState<Set<string>>(new Set());

  const input = useRef<HTMLTextAreaElement>(null);
  const capture = useTextCapture(input, layout, typeText, true);
  const { skipped, enqueue, sendText } = capture;
  const oneShotRef = useRef(oneShot);
  const lastTap = useRef(new Map<string, number>());

  const template = layout?.template ?? "ansi";
  const functionKeys = useMemo(() => phoneFunctionKeys(template), [template]);

  const keyboardShown = useKeyboardViewport(typing);

  const setOneShotKeys = useCallback((next: Set<string>) => {
    oneShotRef.current = next;
    setOneShot(next);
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

  const { take } = capture;
  const syncInput = useCallback(() => {
    const text = take();
    if (!text) return;
    const first = oneShotRef.current.size > 0 ? Array.from(text)[0] : text;
    const rest = text.slice(first.length);
    sendText(first);
    releaseOneShot();
    if (rest) sendText(rest);
  }, [releaseOneShot, sendText, take]);

  const openKeyboard = useCallback(() => {
    setPanel("none");
    const field = input.current;
    if (document.activeElement === field) field?.blur();
    field?.focus({ preventScroll: true });
  }, []);

  const releaseModifiers = useCallback(() => {
    const held = [...new Set([...oneShotRef.current, ...locked])];
    if (held.length === 0) return;
    setOneShotKeys(new Set());
    setLocked(new Set());
    enqueue(() => {
      for (const modifier of held) {
        void handleKeyPress(keys[modifier as keyof typeof keys], false);
      }
    });
  }, [enqueue, handleKeyPress, locked, setOneShotKeys]);

  useEffect(() => {
    if (visible) return;
    input.current?.blur();
    releaseModifiers();
    setMacroMenu(false);
  }, [releaseModifiers, visible]);

  useEffect(() => {
    if (!macroMenu) return;
    const close = (event: PointerEvent) => {
      if ((event.target as Element).closest("[data-macro-menu]")) return;
      event.preventDefault();
      event.stopPropagation();
      setMacroMenu(false);
    };
    document.addEventListener("pointerdown", close, true);
    return () => document.removeEventListener("pointerdown", close, true);
  }, [macroMenu]);

  useLayoutEffect(() => {
    if (!macroMenu) return;
    const fit = () => {
      const bar = root.current;
      if (!bar) return;
      let visibleTop = window.visualViewport?.offsetTop ?? 0;
      for (let node = bar.parentElement; node; node = node.parentElement) {
        if (getComputedStyle(node).overflowY !== "visible")
          visibleTop = Math.max(visibleTop, node.getBoundingClientRect().top);
      }
      setMacroMenuHeight(
        Math.max(40, Math.min(212, bar.getBoundingClientRect().top - visibleTop - 8)),
      );
    };
    fit();
    const viewport = window.visualViewport;
    window.addEventListener("resize", fit);
    viewport?.addEventListener("resize", fit);
    viewport?.addEventListener("scroll", fit);
    return () => {
      window.removeEventListener("resize", fit);
      viewport?.removeEventListener("resize", fit);
      viewport?.removeEventListener("scroll", fit);
    };
  }, [macroMenu]);

  const wasShown = useRef(false);
  useEffect(() => {
    if (wasShown.current && !keyboardShown && panel === "none") setVirtualKeyboardEnabled(false);
    wasShown.current = keyboardShown;
  }, [keyboardShown, panel, setVirtualKeyboardEnabled]);

  const releaseOnUnmount = useRef(releaseModifiers);
  releaseOnUnmount.current = releaseModifiers;
  useEffect(() => () => releaseOnUnmount.current(), []);

  useEffect(() => {
    const leave = () => {
      input.current?.blur();
      releaseModifiers();
    };
    const hidden = () => {
      if (document.hidden) leave();
    };
    document.addEventListener("visibilitychange", hidden);
    window.addEventListener("blur", leave);
    return () => {
      document.removeEventListener("visibilitychange", hidden);
      window.removeEventListener("blur", leave);
    };
  }, [releaseModifiers]);

  const label = (code: string) => phoneLabels[code] ?? keyFace(layout, code, 0, false).main;

  const textField = (
    <textarea
      ref={input}
      aria-label={m.virtual_keyboard_header()}
      data-testid="virtual-keyboard-phone-input"
      className="pointer-events-none fixed top-0 left-0 h-6 w-6 resize-none border-0 bg-transparent p-0 text-base text-transparent caret-transparent shadow-none ring-0 outline-none focus:ring-0 focus:ring-offset-0"
      rows={1}
      autoComplete="off"
      autoCorrect="off"
      autoCapitalize="off"
      spellCheck={false}
      enterKeyHint="enter"
      defaultValue={sentinel}
      onFocus={e => {
        capture.reset();
        e.currentTarget.setSelectionRange(sentinel.length, sentinel.length);
        setTyping(true);
        setVirtualKeyboardEnabled(true);
      }}
      onBlur={() => setTyping(false)}
      onKeyDown={e => e.stopPropagation()}
      onKeyUp={e => e.stopPropagation()}
      onCompositionStart={capture.compositionStart}
      onCompositionEnd={() => {
        capture.compositionEnd();
        syncInput();
      }}
      onInput={syncInput}
    />
  );

  if (!visible) {
    return (
      <div className="relative">
        {textField}
        <CornerButton onArrow={pressKey} onTap={openKeyboard} />
      </div>
    );
  }

  return (
    <div
      ref={root}
      className="relative border-t border-line bg-column px-1 pt-1 pb-[max(4px,env(safe-area-inset-bottom))]"
      data-testid="virtual-keyboard-phone"
      onTouchEnd={e => {
        if (!(e.target as Element).closest("[role=button], [role=menuitem]")) e.preventDefault();
      }}
    >
      {textField}

      {skipped && (
        <div
          data-testid="virtual-keyboard-phone-skipped"
          className="pointer-events-none absolute inset-x-1 top-1 z-10 flex h-10 items-center justify-center gap-1.5 rounded-lg bg-amber-500 px-3 text-sm whitespace-nowrap text-white shadow-md [@media(max-height:500px)]:h-8"
        >
          <ArrowLineDownIcon className="h-4 w-4" />
          <span>{skipped}</span>
          <span className="opacity-80">· {layout?.name}</span>
        </div>
      )}

      {macroMenu && (
        <div
          role="menu"
          aria-label={m.macros_title()}
          data-macro-menu
          data-testid="virtual-keyboard-phone-macros"
          className="absolute bottom-full left-1 z-20 mb-1 max-w-[calc(100%-8px)] min-w-44 animate-appear overflow-y-auto rounded-xl bg-column p-1 shadow-panel motion-reduce:animate-none"
          style={{ maxHeight: macroMenuHeight }}
        >
          {macros.map(macro => (
            <PhoneKey
              key={macro.id}
              row
              label={macro.name}
              className="h-10"
              onPress={() => {
                setMacroMenu(false);
                void executeMacro(macro.steps);
              }}
            />
          ))}
          {macros.length === 0 && (
            <PhoneKey
              row
              label={m.macros_add_new_macro()}
              icon={<PlusIcon className="size-4 shrink-0 text-ink-subtle" />}
              className="h-10"
              onPress={() => {
                setVirtualKeyboardEnabled(false);
                navigateTo("/settings/macros");
              }}
            />
          )}
        </div>
      )}

      <KeyBar
        className={keyHeight}
        onArrow={pressKey}
        leading={
          <div data-macro-menu className="h-full shrink-0">
            <PhoneKey
              code="Macros"
              label={m.macros_title()}
              className="w-12"
              down={macroMenu}
              expanded={macroMenu}
              icon={<CommandIcon className="size-4" />}
              onPress={() => setMacroMenu(open => !open)}
            />
          </div>
        }
        trailing={
          <PhoneKey
            code="Keyboard"
            label={m.virtual_keyboard_header()}
            className="w-12 shrink-0"
            down
            icon={<KeyboardIcon className="h-5 w-5" />}
            onPress={() => setVirtualKeyboardEnabled(false)}
          />
        }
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
          native
          onPress={() => {
            if (panel === "functions") return openKeyboard();
            setPanel("functions");
            input.current?.blur();
          }}
        />
      </KeyBar>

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
