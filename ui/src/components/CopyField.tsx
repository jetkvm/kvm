import { CheckIcon } from "@phosphor-icons/react/Check";
import { CopyIcon } from "@phosphor-icons/react/Copy";

import notifications from "@/notifications";
import { Button } from "@components/Button";
import { useCopyToClipboard } from "@components/useCopyToClipBoard";
import { m } from "@localizations/messages.js";

export function CopyField({ value, testId }: { value: string; testId?: string }) {
  const { copy, isCopied } = useCopyToClipboard(1500);

  return (
    <div data-field className="flex items-center">
      <div className="flex h-9 min-w-0 flex-1 items-center rounded-l-lg bg-control px-3 font-mono text-xs whitespace-nowrap text-ink ring-1 ring-line-strong select-all ring-inset">
        <span className="truncate">{value}</span>
      </div>
      <Button
        className="-ml-px rounded-l-none"
        size="SM"
        type="button"
        theme="light"
        LeadingIcon={isCopied ? CheckIcon : CopyIcon}
        aria-label={isCopied ? m.copied() : m.copy()}
        data-testid={testId}
        disabled={!value}
        onClick={async () => {
          if (!(await copy(value))) notifications.error(m.clipboard_copy_blocked());
        }}
      />
    </div>
  );
}
