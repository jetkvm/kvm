import React from "react";

import { cx } from "@/cva.config";

export default function ExtLink({
  className,
  href,
  target,
  "aria-label": ariaLabel,
  children,
}: {
  className?: string;
  href: string;
  target?: string;
  "aria-label"?: string;
  children: React.ReactNode;
}) {
  return (
    <a
      className={cx(className)}
      target={target ?? "_blank"}
      aria-label={ariaLabel}
      rel="noopener noreferrer"
      href={href}
    >
      {children}
    </a>
  );
}
