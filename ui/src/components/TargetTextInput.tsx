import { useCallback, useRef } from "react";

import { insertedText } from "@/keyboardPaste";
import { m } from "@localizations/messages.js";

export const targetTextInputId = "targetTextInput";

// A soft keyboard would pop up on touch devices, so the input mode is "none"
// there. Elsewhere it stays default: "none" also switches off the OS text
// services for the control on Windows, which dictation tools insert through.
const coarsePointer =
  typeof window !== "undefined" && window.matchMedia?.("(pointer: coarse)").matches;

// Hidden text field that holds the keyboard focus while the video is used.
// Dictation tools, IMEs and accessibility clients need an editable control to
// insert into; ordinary typing never reaches it because the video's key
// handler takes every key first. What lands in it goes to onText, which types
// it into the target. The device page's focus trap keeps the focus on it.
export default function TargetTextInput({ onText }: { onText: (text: string) => void }) {
  const lastValue = useRef("");
  const clearTimer = useRef(0);

  const take = useCallback(
    (field: HTMLTextAreaElement) => {
      const value = field.value;
      const text = insertedText(lastValue.current, value);
      lastValue.current = value;
      // The text stays in the field for a moment: a dictation tool may read
      // it back to confirm the paste landed before it restores the clipboard.
      window.clearTimeout(clearTimer.current);
      clearTimer.current = window.setTimeout(() => {
        field.value = "";
        lastValue.current = "";
      }, 3000);
      if (text) onText(text);
    },
    [onText],
  );

  return (
    <textarea
      id={targetTextInputId}
      tabIndex={-1}
      aria-label={m.video_text_input_label()}
      autoComplete="off"
      autoCapitalize="off"
      autoCorrect="off"
      spellCheck={false}
      inputMode={coarsePointer ? "none" : undefined}
      onInput={e => {
        // Composition text is taken when the IME commits it.
        if ((e.nativeEvent as InputEvent).isComposing) return;
        take(e.currentTarget);
      }}
      onCompositionEnd={e => take(e.currentTarget)}
      className="pointer-events-none absolute top-0 left-0 h-8 w-48 resize-none overflow-hidden opacity-0"
    />
  );
}
