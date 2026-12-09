import { ReactNode } from "react";

import { cx } from "@/cva.config";

export function InfoRow({
  label,
  children,
  className,
}: {
  label: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div className="flex justify-between gap-x-6 border-t border-slate-800/10 pt-2 dark:border-slate-300/20">
      <span className="shrink-0 text-sm text-slate-600 dark:text-slate-400">{label}</span>
      <span className={cx("text-right text-sm font-medium break-all", className)}>{children}</span>
    </div>
  );
}
