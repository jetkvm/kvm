import { CheckIcon } from "@phosphor-icons/react/Check";
import { XCircleIcon } from "@phosphor-icons/react/XCircle";
import type { ReactNode } from "react";

import LoadingSpinner from "@components/LoadingSpinner";
import { cx } from "@/cva.config";

export type CheckState = "passed" | "failed" | "running" | "pending";

export function CheckMark({ state }: { state: CheckState }) {
  return (
    <span className="flex size-4 shrink-0 items-center justify-center">
      {state === "passed" && <CheckIcon weight="bold" className="size-3.5 text-green-600" />}
      {state === "failed" && <XCircleIcon weight="fill" className="size-4 text-red-500" />}
      {state === "running" && <LoadingSpinner className="size-3.5 text-accent" />}
      {state === "pending" && <span className="size-1 rounded-full bg-line-strong" />}
    </span>
  );
}

export const checkTone = (state: CheckState) =>
  cx(
    state === "passed" && "text-ink-muted",
    (state === "failed" || state === "running") && "font-medium text-ink",
    state === "pending" && "text-ink-faint",
  );

export function CheckList({ items }: { items: { name: ReactNode; state: CheckState }[] }) {
  return (
    <ul className="space-y-1.5 text-[12.5px] leading-5">
      {items.map(({ name, state }, index) => (
        <li
          key={index}
          className={cx("flex items-center gap-x-2 whitespace-nowrap", checkTone(state))}
        >
          <CheckMark state={state} />
          {name}
        </li>
      ))}
    </ul>
  );
}
