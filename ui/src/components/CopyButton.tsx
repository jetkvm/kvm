import { CheckIcon } from "@phosphor-icons/react/Check";
import { CopyIcon } from "@phosphor-icons/react/Copy";

import { useCopyToClipboard } from "@components/useCopyToClipBoard";
import { m } from "@localizations/messages.js";
import { cx } from "@/cva.config";

const glyph =
  "col-start-1 row-start-1 size-4 transition-[opacity,scale,filter] duration-150 ease-out motion-reduce:transition-none";
const hidden = "scale-50 opacity-0 blur-[2px]";

export function CopyButton({ text, className }: { text: string; className?: string }) {
  const { copy, isCopied } = useCopyToClipboard(1500);

  return (
    <button
      type="button"
      aria-label={m.copy()}
      title={m.copy()}
      onClick={() => void copy(text)}
      className={cx(
        "grid size-7 shrink-0 cursor-pointer place-items-center rounded-md text-ink-subtle transition-colors outline-none",
        "hover:bg-surface-strong hover:text-ink active:scale-[0.96]",
        "focus-visible:outline-[3px] focus-visible:outline-offset-1 focus-visible:outline-accent/60",
        className,
      )}
    >
      <CopyIcon aria-hidden className={cx(glyph, isCopied && hidden)} />
      <CheckIcon
        aria-hidden
        weight="bold"
        className={cx(glyph, "text-green-600 dark:text-green-400", !isCopied && hidden)}
      />
      <span role="status" className="sr-only">
        {isCopied ? m.copied() : ""}
      </span>
    </button>
  );
}
