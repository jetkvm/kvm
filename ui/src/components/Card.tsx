import React, { forwardRef } from "react";

import { cx } from "@/cva.config";

interface CardPropsType {
  children: React.ReactNode;
  className?: string;
}

export const Panel = forwardRef<HTMLDivElement, CardPropsType>(({ children, className }, ref) => {
  return (
    <div ref={ref} className={cx("w-full rounded-xl bg-column shadow-panel", className)}>
      {children}
    </div>
  );
});

Panel.displayName = "Panel";

export function optionTile(selected: boolean) {
  return cx(
    "rounded-lg transition outline-none select-none ring-inset",
    "active:duration-75 not-disabled:active:translate-y-px not-disabled:active:brightness-95",
    "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent",
    selected
      ? "bg-surface-hover ring-[1.5px] ring-accent"
      : "bg-surface ring-1 ring-transparent hover:bg-surface-hover",
  );
}

const Card = forwardRef<HTMLDivElement, CardPropsType>(({ children, className }, ref) => {
  return (
    <div ref={ref} className={cx("w-full rounded-lg bg-surface", className)}>
      {children}
    </div>
  );
});

Card.displayName = "Card";

export default Card;
