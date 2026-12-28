import type { Ref } from "react";

export default function TypingField({ ref }: { ref: Ref<HTMLTextAreaElement> }) {
  return (
    <textarea
      ref={ref}
      aria-hidden
      data-typing-field
      tabIndex={-1}
      autoComplete="off"
      autoCorrect="off"
      autoCapitalize="off"
      spellCheck={false}
      className="pointer-events-none absolute top-0 left-0 h-px w-px resize-none opacity-0"
    />
  );
}
