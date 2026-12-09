import { cx } from "@/cva.config";
import LoadingSpinner from "@components/LoadingSpinner";

type SettingsItemSize = "SM" | "MD";

interface SettingsItemProps {
  readonly title: string;
  readonly description?: string | React.ReactNode;
  readonly badge?: string;
  readonly badgeTheme?: keyof typeof badgeTheme;
  readonly className?: string;
  readonly loading?: boolean;
  readonly status?: keyof typeof statusDot;
  readonly children?: React.ReactNode;
  readonly action?: React.ReactNode;
  readonly size?: SettingsItemSize;
}

const badgeTheme = {
  neutral: "bg-surface-strong text-ink-muted",
  info: "bg-blue-700/10 text-blue-700 dark:bg-blue-400/15 dark:text-blue-300",
  success: "bg-green-600/10 text-green-700 dark:bg-green-400/15 dark:text-green-300",
  warning: "bg-yellow-500/15 text-yellow-800 dark:bg-yellow-400/15 dark:text-yellow-200",
  danger: "bg-red-600/10 text-red-700 dark:bg-red-400/15 dark:text-red-300",
};

const statusDot = {
  ok: "bg-green-500",
  attention: "bg-amber-500",
  error: "bg-red-500",
};

const row = "flex min-w-0 flex-1 flex-wrap items-center justify-between gap-x-6 gap-y-2";
const control =
  "ml-auto max-w-full shrink-0 max-md:field:w-full max-md:field:*:w-full! max-md:field:*:max-w-none! max-md:field:[&>*>div]:min-w-0 max-md:field:[&>*>div]:grow";

export function SettingsItem(props: SettingsItemProps) {
  const {
    title,
    description,
    badge,
    badgeTheme: badgeThemeProp = "neutral",
    children,
    action,
    className,
    loading,
    status,
    size = "MD",
  } = props;
  const isSM = size === "SM";

  const text = (
    <div className={cx("flex-1 space-y-0.5", description ? "min-w-40" : "min-w-fit")}>
      <div className="flex items-center gap-x-2">
        <div
          className={cx(
            "flex items-center font-medium text-ink",
            isSM ? "text-[13px] leading-5" : "text-sm leading-5 md:text-[13px]",
          )}
        >
          {status && (
            <span
              aria-hidden
              className={cx("mr-2 size-1.5 shrink-0 rounded-full", statusDot[status])}
            />
          )}
          {title}
          {badge && (
            <span
              className={cx(
                "ml-2 rounded-full px-2 py-1 text-[11px] leading-none font-medium",
                badgeTheme[badgeThemeProp],
              )}
            >
              {badge}
            </span>
          )}
        </div>
        {loading && <LoadingSpinner className="h-4 w-4 text-accent-ink" />}
      </div>
      {description && (
        <div
          className={cx(
            "text-ink-subtle",
            isSM ? "text-xs leading-4" : "text-[13px] leading-5 md:text-[12.5px] md:leading-[18px]",
          )}
        >
          {description}
        </div>
      )}
    </div>
  );

  if (!children) {
    return (
      <div className={cx(row, "select-none", className)}>
        {text}
        {action && <div className={control}>{action}</div>}
      </div>
    );
  }

  const field = (
    <label className={cx(row, "select-none", !action && className)}>
      {text}
      <div className={control}>{children}</div>
    </label>
  );

  if (!action) return field;

  return (
    <div className={cx("flex flex-wrap items-center gap-x-3 gap-y-2", className)}>
      {field}
      <div className="shrink-0">{action}</div>
    </div>
  );
}
