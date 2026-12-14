import { RefObject, useCallback, useEffect, useRef, useState } from "react";

import type { KeyboardLayout } from "@/keyboardLayouts";

export const sentinel = " ".repeat(8);

interface MirrorChar {
  char: string;
  typed: boolean;
}

const sentinelMirror = (): MirrorChar[] => Array.from(sentinel, char => ({ char, typed: true }));

export default function useTextCapture(
  input: RefObject<HTMLTextAreaElement | null>,
  layout: KeyboardLayout | null,
  typeText: (text: string) => Promise<void>,
  typeWhileComposing: boolean,
) {
  const mirror = useRef<MirrorChar[]>(sentinelMirror());
  const composing = useRef(false);
  const queue = useRef<Promise<void>>(Promise.resolve());
  const skippedTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const [skipped, setSkipped] = useState<string | null>(null);

  const reset = useCallback(() => {
    mirror.current = sentinelMirror();
    if (input.current) input.current.value = sentinel;
  }, [input]);

  const enqueue = useCallback((task: () => Promise<void> | void) => {
    const next = queue.current.then(task).catch(() => undefined);
    queue.current = next;
    return next;
  }, []);

  const showSkipped = useCallback((chars: string) => {
    setSkipped(chars);
    clearTimeout(skippedTimer.current);
    skippedTimer.current = setTimeout(() => setSkipped(null), 2500);
  }, []);

  const sendText = useCallback(
    (text: string) =>
      enqueue(() =>
        typeText(text).catch(() => {
          reset();
          showSkipped(text.replaceAll("\b", ""));
        }),
      ),
    [enqueue, reset, showSkipped, typeText],
  );

  const take = useCallback(() => {
    const field = input.current;
    if (!field || (composing.current && !typeWhileComposing)) return "";
    const next = Array.from(field.value.normalize("NFC"));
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

    mirror.current = [...previous.slice(0, common), ...added];
    if (!composing.current) reset();
    return text;
  }, [input, layout, reset, showSkipped, typeWhileComposing]);

  useEffect(() => () => clearTimeout(skippedTimer.current), []);

  const compositionStart = useCallback(() => {
    composing.current = true;
  }, []);
  const compositionEnd = useCallback(() => {
    composing.current = false;
  }, []);

  return { skipped, enqueue, sendText, take, reset, compositionStart, compositionEnd };
}
