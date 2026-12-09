import { CheckIcon } from "@phosphor-icons/react/Check";

import { m } from "@localizations/messages.js";

export interface UpdatePart {
  pending: boolean;
  status: string;
  progress: number;
  complete: boolean;
}

export default function UpdatingStatusCard({
  label,
  part,
  testIdPrefix,
}: {
  label: string;
  part: UpdatePart;
  testIdPrefix?: string;
}) {
  const getPhaseTestId = () => {
    if (!testIdPrefix) return undefined;
    const statusLower = part.status.toLowerCase();
    if (statusLower.includes("download")) return `${testIdPrefix}-download-progress`;
    if (statusLower.includes("verif")) return `${testIdPrefix}-verification-progress`;
    if (statusLower.includes("install")) return `${testIdPrefix}-installation-progress`;
    return `${testIdPrefix}-progress`;
  };

  const phaseTestId = getPhaseTestId();
  const percent = Math.round(part.progress);

  return (
    <div className="space-y-2" data-testid={phaseTestId}>
      <div className="flex items-center justify-between gap-x-4 text-[13px] leading-5">
        <span className="min-w-0 font-medium wrap-anywhere text-ink">{label}</span>
        {percent < 100 ? (
          <span
            className="text-ink-muted tabular-nums"
            data-testid={phaseTestId ? `${phaseTestId}-text` : undefined}
          >{`${percent}%`}</span>
        ) : (
          <CheckIcon weight="bold" className="size-4 shrink-0 text-accent-ink" />
        )}
      </div>
      <div
        className="h-1 overflow-hidden rounded-full bg-line-strong"
        role="progressbar"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-label={m.general_update_status_progress({ part: label })}
      >
        <div
          className="h-full rounded-full bg-accent transition-[width] duration-500 ease-linear motion-reduce:transition-none"
          style={{ width: `${part.progress}%` }}
        />
      </div>
      <div className="text-[12.5px] leading-[18px] text-ink-subtle">{part.status}</div>
    </div>
  );
}
