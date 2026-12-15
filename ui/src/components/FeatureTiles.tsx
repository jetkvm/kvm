import type { ComponentType, ReactNode } from "react";

import { cx } from "@/cva.config";
import { cardArt, cardDescription, cardGlow, cardShell, cardTitle } from "@components/LinkCard";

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

export interface FeatureCard {
  title: string;
  description: string;
  art: ReactNode;
}

export function FeatureCards({ features }: { features: FeatureCard[] }) {
  return (
    <ul className="grid gap-2 sm:grid-cols-2">
      {features.map(({ title, description, art }) => (
        <li key={title} className={cardShell}>
          <span aria-hidden className={cardGlow} />
          <span className="block p-4">
            <span className={cardTitle}>{title}</span>
            <span className={cx(cardDescription, "text-pretty")}>{description}</span>
          </span>
          <span aria-hidden className={cardArt}>
            {art}
          </span>
        </li>
      ))}
    </ul>
  );
}
