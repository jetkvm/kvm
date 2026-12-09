import { ArrowRightIcon } from "@phosphor-icons/react/ArrowRight";

export interface NetworkChange {
  label: string;
  from: string;
  to: string;
}

export function NetworkChanges({ changes }: { changes: NetworkChange[] }) {
  return (
    <dl className="divide-y divide-line well">
      {changes.map(change => (
        <div
          key={change.label}
          className="flex flex-wrap items-center justify-between gap-x-3 gap-y-0.5 px-3 py-2"
        >
          <dt className="font-medium text-ink">{change.label}</dt>
          <dd className="flex items-center gap-1.5 font-mono text-xs text-ink-subtle">
            {change.from || "—"}
            <ArrowRightIcon aria-hidden className="size-3 shrink-0" />
            <span className="text-ink">{change.to || "—"}</span>
          </dd>
        </div>
      ))}
    </dl>
  );
}
