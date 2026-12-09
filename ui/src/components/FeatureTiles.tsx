import type { ComponentType } from "react";

import { cx } from "@/cva.config";

export interface Feature {
  icon: ComponentType<{ className?: string }>;
  title: string;
  description: string;
}

export function FeatureTiles({ features }: { features: Feature[] }) {
  const row = features.length === 3;
  return (
    <ul className={cx("grid gap-2", row ? "grid-cols-1 sm:grid-cols-3" : "grid-cols-2")}>
      {features.map(({ icon: Icon, title, description }) => (
        <li key={title} className={cx("rounded-xl bg-surface p-4", row && "flex gap-x-3 sm:block")}>
          <Icon className="size-6 shrink-0 text-accent-ink" />
          <div className={row ? "sm:mt-3" : "mt-3"}>
            <div className="text-sm leading-5 font-medium text-ink">{title}</div>
            <div className="mt-0.5 text-[13px] leading-5 text-pretty text-ink-subtle">
              {description}
            </div>
          </div>
        </li>
      ))}
    </ul>
  );
}
