import { ReactNode } from "react";

export function InfoRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex justify-between gap-x-6">
      <span className="shrink-0 text-sm leading-5 font-medium text-ink md:text-[13px]">
        {label}
      </span>
      <span className="text-right text-sm leading-5 break-all text-ink-muted tabular-nums md:text-[13px]">
        {children}
      </span>
    </div>
  );
}
