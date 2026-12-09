import { useId, type ReactNode } from "react";

import { Button, type ButtonPropsType } from "@components/Button";
import { cx } from "@/cva.config";

export function SettingsSection({
  title,
  description,
  action,
  status,
  footer,
  className,
  children,
}: {
  title?: ReactNode;
  description?: ReactNode;
  action?: Omit<
    ButtonPropsType,
    "size" | "theme" | "fullWidth" | "textAlign" | "className" | "data-testid"
  >;
  status?: string;
  footer?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  const headingId = useId();

  return (
    <section aria-labelledby={title ? headingId : undefined} className="space-y-2">
      {(title || action || status) && (
        <div className="flex items-end justify-between gap-x-4 px-1">
          <div className="min-w-0">
            {title && (
              <h2
                id={headingId}
                className="text-[15px] leading-6 font-semibold text-ink md:text-sm md:leading-5"
              >
                {title}
              </h2>
            )}
            {description && (
              <p className="text-[13px] leading-5 text-ink-subtle md:text-[12.5px]">
                {description}
              </p>
            )}
          </div>
          {status && (
            <span className="shrink-0 text-[13px] leading-5 text-ink-subtle">{status}</span>
          )}
          {action && (
            <div className="-mr-1 shrink-0">
              <Button size="XS" theme="blank" type="button" {...action} />
            </div>
          )}
        </div>
      )}
      <div
        className={cx(
          "rounded-xl bg-surface *:px-4 *:py-3.5 empty:hidden *:empty:hidden md:*:py-3 [&>:not(:empty)~:not(:empty)]:border-t [&>:not(:empty)~:not(:empty)]:border-line",
          className,
        )}
      >
        {children}
      </div>
      {footer && <p className="px-4 text-xs leading-5 text-ink-subtle">{footer}</p>}
    </section>
  );
}
