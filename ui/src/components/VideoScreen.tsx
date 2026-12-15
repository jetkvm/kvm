import type { ComponentProps, ComponentType, ReactNode } from "react";

import LoadingSpinner from "@components/LoadingSpinner";
import { cx } from "@/cva.config";

export function VideoScreen({ className, children, ...rest }: ComponentProps<"div">) {
  return (
    <div
      {...rest}
      className={cx("pointer-events-auto h-full w-full overflow-y-auto bg-column", className)}
    >
      <div className="flex min-h-full items-center justify-center p-6 md:p-8">{children}</div>
    </div>
  );
}

export function ScreenHeading({
  Icon,
  busy,
  large,
  tone = "warning",
  title,
  description,
}: {
  Icon?: ComponentType<{ className?: string; weight?: "fill" }>;
  busy?: boolean;
  large?: boolean;
  tone?: "warning" | "ok";
  title: ReactNode;
  description?: ReactNode;
}) {
  return (
    <div
      className={cx(
        large ? "flex w-full max-w-md flex-col items-center gap-y-5 text-center" : "space-y-3",
      )}
    >
      <span
        className={cx(
          "grid place-items-center bg-surface",
          large ? "size-12 rounded-xl" : "size-9 rounded-[9px]",
        )}
      >
        {busy ? (
          <LoadingSpinner className={cx("text-accent", large ? "size-6" : "size-[18px]")} />
        ) : (
          Icon && (
            <Icon
              weight="fill"
              className={cx(
                tone === "ok" ? "text-green-600" : "text-amber-500",
                large ? "size-6" : "size-5",
              )}
            />
          )
        )}
      </span>
      <div className={large ? "space-y-2" : "space-y-1"}>
        <h2
          className={cx(
            "font-semibold text-ink",
            large
              ? "text-2xl leading-8 tracking-[-0.02em] text-balance"
              : "text-base leading-6 tracking-[-0.01em]",
          )}
        >
          {title}
        </h2>
        {description && (
          <p
            className={cx(
              "text-ink-muted",
              large ? "text-[15px] leading-6 text-pretty" : "text-[13px] leading-5",
            )}
          >
            {description}
          </p>
        )}
      </div>
    </div>
  );
}

export function ScreenStatus({ text, children }: { text: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-y-3 text-center">
      <LoadingSpinner className="size-5 text-accent" />
      <p className="text-[13px] leading-5 text-ink-muted">{text}</p>
      {children}
    </div>
  );
}
