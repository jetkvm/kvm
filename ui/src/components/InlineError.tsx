import { Button } from "@components/Button";
import { m } from "@localizations/messages.js";

export function InlineError({ text, onRetry }: { text: string; onRetry?: () => void }) {
  return (
    <div role="alert" className="flex items-start justify-between gap-x-3">
      <p className="min-w-0 text-[12.5px] leading-5 break-words text-danger-ink">{text}</p>
      {onRetry && (
        <div className="shrink-0">
          <Button size="XS" theme="light" text={m.retry()} onClick={onRetry} />
        </div>
      )}
    </div>
  );
}
