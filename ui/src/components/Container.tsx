import { ReactNode } from "react";

import { cx } from "@/cva.config";

export default function Container({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  return <div className={cx("mx-auto h-full w-full px-8", className)}>{children}</div>;
}
