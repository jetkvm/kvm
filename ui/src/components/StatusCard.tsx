import type { ReactNode } from "react";
import { ArrowCircleUpIcon } from "@phosphor-icons/react/ArrowCircleUp";
import { CheckCircleIcon } from "@phosphor-icons/react/CheckCircle";
import { XCircleIcon } from "@phosphor-icons/react/XCircle";

import { cx } from "@/cva.config";
import { Panel } from "@components/Card";
import LoadingSpinner from "@components/LoadingSpinner";

export type StatusCardState = "offer" | "busy" | "done" | "failed";

const fills: Record<StatusCardState, string> = {
  offer: "bg-accent",
  busy: "bg-accent",
  done: "bg-green-600",
  failed: "bg-red-500",
};

function StateIcon({ state }: { state: StatusCardState }) {
  switch (state) {
    case "busy":
      return <LoadingSpinner className="size-5 shrink-0 text-accent" />;
    case "done":
      return <CheckCircleIcon weight="fill" className="size-5 shrink-0 text-green-600" />;
    case "failed":
      return <XCircleIcon weight="fill" className="size-5 shrink-0 text-red-500" />;
    case "offer":
      return <ArrowCircleUpIcon weight="fill" className="size-5 shrink-0 text-accent" />;
  }
}

export function StatusCard({
  state,
  title,
  description,
  progress,
  children,
}: {
  state: StatusCardState;
  title: string;
  description?: ReactNode;
  progress?: number;
  children?: ReactNode;
}) {
  return (
    <Panel className="overflow-hidden select-none">
      <div className="flex items-center justify-between gap-x-3 py-2.5 pr-2.5 pl-3.5">
        <div className="flex min-w-0 grow items-center gap-x-3">
          <StateIcon state={state} />
          <div className="min-w-0 grow">
            <div className="truncate text-[13px] leading-5 font-semibold text-ink">{title}</div>
            {description && (
              <div className="text-[13px] leading-[18px] text-ink-muted">{description}</div>
            )}
            {progress !== undefined && (
              <div className="mt-2 mb-0.5 h-1 overflow-hidden rounded-full bg-line-strong">
                <div
                  className={cx(
                    "h-full rounded-full transition-[width] duration-200 motion-reduce:transition-none",
                    fills[state],
                  )}
                  style={{ width: `${progress}%` }}
                />
              </div>
            )}
          </div>
        </div>
        {children && <div className="pointer-events-auto flex shrink-0 gap-x-2">{children}</div>}
      </div>
    </Panel>
  );
}
