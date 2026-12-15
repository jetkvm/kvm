import { useEffect, useId, useRef } from "react";
import { AnimatePresence, motion } from "framer-motion";
import { ArrowRightIcon } from "@phosphor-icons/react/ArrowRight";
import { CursorIcon } from "@phosphor-icons/react/Cursor";
import { KeyboardIcon } from "@phosphor-icons/react/Keyboard";
import { LockSimpleIcon } from "@phosphor-icons/react/LockSimple";

import { Button } from "@components/Button";
import { keycap } from "@components/LinkCardArt";
import { useUiStore } from "@hooks/stores";
import { cx } from "@/cva.config";
import { isMac } from "@/utils";
import { m } from "@localizations/messages.js";

const chords = () =>
  isMac() ? [["⌘", "T"], ["⌘", "W"], ["Esc"]] : [["Ctrl", "T"], ["Alt", "Tab"], ["Esc"]];

const largeKeycap = cx(keycap, "h-6 min-w-6 justify-center px-2 text-[11.5px] text-accent-ink");

function LockArt({ keyboard }: { keyboard: boolean }) {
  return (
    <div
      aria-hidden
      className="relative isolate flex h-[168px] items-center justify-center gap-x-5 overflow-hidden rounded-xl bg-surface select-none"
    >
      <span className="pointer-events-none absolute inset-0 -z-10 bg-radial-[at_100%_100%] from-accent/30 to-transparent to-70% opacity-60 dark:from-accent/45" />
      {keyboard && (
        <>
          <span className="flex flex-col items-end gap-y-2">
            {chords().map(chord => (
              <span key={chord.join()} className="flex items-center gap-x-1">
                {chord.map(key => (
                  <span key={key} className={largeKeycap}>
                    {key}
                  </span>
                ))}
              </span>
            ))}
          </span>
          <ArrowRightIcon weight="bold" className="size-4 shrink-0 text-accent-ink/50" />
        </>
      )}
      <span className="relative block h-[104px] w-[168px] shrink-0 rounded-lg bg-[#0d1524] p-2 ring-1 shadow-panel ring-white/10">
        <span className="flex gap-x-1">
          <span className="h-1.5 w-8 rounded-full bg-white/15" />
          <span className="h-1.5 w-5 rounded-full bg-white/10" />
        </span>
        <span className="mt-2 block h-10 w-24 rounded-md bg-white/[0.07] ring-1 ring-white/10" />
        <CursorIcon
          weight="fill"
          className="absolute top-9 left-14 size-5 text-white drop-shadow-[0_1px_2px_rgb(0_0_0/0.6)] motion-safe:animate-lockPointer"
        />
        <span className="absolute -right-2 -bottom-2 flex size-7 items-center justify-center rounded-full bg-accent text-white ring-4 ring-surface">
          <LockSimpleIcon weight="fill" className="size-3.5" />
        </span>
      </span>
    </div>
  );
}

export function InputLockDialog({
  show,
  keyboard,
  onLock,
  onClose,
}: {
  show: boolean;
  keyboard: boolean;
  onLock: () => void;
  onClose: () => void;
}) {
  const titleId = useId();
  const lockRef = useRef<HTMLButtonElement>(null);
  const setDisableVideoFocusTrap = useUiStore(state => state.setDisableVideoFocusTrap);

  useEffect(() => {
    if (!show) return;
    setDisableVideoFocusTrap(true);
    lockRef.current?.focus({ preventScroll: true });
    return () => setDisableVideoFocusTrap(false);
  }, [show, setDisableVideoFocusTrap]);

  const lines = [
    ...(keyboard
      ? [
          {
            icon: KeyboardIcon,
            text: m.input_lock_keyboard_description({ shortcut: isMac() ? "⌘T" : "Ctrl+T" }),
          },
        ]
      : []),
    { icon: CursorIcon, text: m.input_lock_pointer_description() },
  ];

  return (
    <AnimatePresence>
      {show && (
        <motion.div
          className="pointer-events-auto absolute inset-0 z-20 flex items-center justify-center bg-slate-950/35 p-4 dark:bg-black/60"
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          transition={{ duration: 0.2, ease: "easeOut" }}
          onClick={onClose}
          onKeyDown={event => {
            event.stopPropagation();
            if (event.key === "Escape") onClose();
          }}
          onKeyUp={event => event.stopPropagation()}
        >
          <motion.div
            role="dialog"
            aria-modal="true"
            aria-labelledby={titleId}
            data-testid="input-lock-dialog"
            className="w-full max-w-[460px] rounded-2xl bg-column p-5 text-left shadow-panel"
            initial={{ scale: 0.97 }}
            animate={{ scale: 1 }}
            exit={{ scale: 0.97 }}
            transition={{ duration: 0.2, ease: [0.23, 1, 0.32, 1] }}
            onClick={event => event.stopPropagation()}
          >
            <h2 id={titleId} className="text-[15px] leading-6 font-semibold text-ink">
              {keyboard ? m.input_lock_title() : m.input_lock_pointer_only_title()}
            </h2>
            <div className="mt-3">
              <LockArt keyboard={keyboard} />
            </div>
            <ul className="mt-4 space-y-2 text-[13px] leading-5 text-ink-muted">
              {lines.map(({ icon: Icon, text }) => (
                <li key={text} className="flex gap-x-2.5">
                  <Icon aria-hidden className="mt-0.5 size-4 shrink-0 text-ink-subtle" />
                  {text}
                </li>
              ))}
            </ul>
            <div className="mt-5 flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
              <p className="text-[13px] leading-5 text-ink-subtle">
                {keyboard ? m.input_lock_unlock_hint() : m.input_lock_unlock_hint_press()}
              </p>
              <div className="ml-auto flex gap-2">
                <Button size="SM" theme="light" text={m.welcome_not_now()} onClick={onClose} />
                <Button
                  ref={lockRef}
                  size="SM"
                  theme="primary"
                  text={m.video_pointer_lock_action()}
                  data-testid="pointer-lock"
                  onClick={onLock}
                />
              </div>
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  );
}
