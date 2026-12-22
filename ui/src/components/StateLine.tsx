import { cx } from "@/cva.config";
import LoadingSpinner from "@components/LoadingSpinner";

export type Tone = "ok" | "attention" | "error" | "idle" | "busy";

const tones: Record<Tone, { dot: string; text: string }> = {
  ok: { dot: "bg-green-500", text: "text-green-700 dark:text-green-400" },
  attention: { dot: "bg-amber-500", text: "text-amber-700 dark:text-amber-400" },
  error: { dot: "bg-red-500", text: "text-danger-ink" },
  idle: { dot: "bg-ink-faint", text: "text-ink-subtle" },
  busy: { dot: "", text: "text-ink-subtle" },
};

export function StateLine({
  tone,
  label,
  hint,
  testId,
}: {
  tone: Tone;
  label: string;
  hint?: string;
  testId?: string;
}) {
  return (
    <span className="flex flex-wrap items-center gap-x-1.5">
      {tone === "busy" ? (
        <LoadingSpinner className="size-3 text-ink-subtle" />
      ) : (
        <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", tones[tone].dot)} />
      )}
      <span
        data-testid={testId && `${testId}-status`}
        className={cx("font-medium", tones[tone].text)}
      >
        {label}
      </span>
      {hint && <span data-testid={testId && `${testId}-detail`}>{hint}</span>}
    </span>
  );
}
