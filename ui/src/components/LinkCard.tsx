import { ArrowRightIcon } from "@phosphor-icons/react/ArrowRight";
import { ArrowUpRightIcon } from "@phosphor-icons/react/ArrowUpRight";
import { CheckIcon } from "@phosphor-icons/react/Check";
import type { ReactNode } from "react";
import { Link } from "react-router";

import { cx } from "@/cva.config";
import LoadingSpinner from "@components/LoadingSpinner";

export const cardShell =
  "relative isolate flex min-h-[168px] flex-col overflow-hidden rounded-xl bg-surface select-none";

export const cardGlow =
  "pointer-events-none absolute inset-0 -z-10 bg-radial-[at_100%_100%] from-accent/30 to-transparent to-70% opacity-60 dark:from-accent/45";

export const cardArt =
  "pointer-events-none @container mt-auto -mb-7 ml-auto block h-[104px] w-[66%] min-w-0 *:-mr-7 *:@max-[90px]:hidden [mask-image:linear-gradient(to_bottom,black_50%,transparent)]";

export const cardTitle = "block text-sm leading-5 font-medium text-ink md:text-[13px]";

export const cardDescription =
  "block text-[13px] leading-5 text-ink-subtle md:text-[12.5px] md:leading-[18px]";

export function LinkCards({ children }: { children: ReactNode }) {
  return <div className="grid gap-2 sm:grid-cols-2 sm:*:last:odd:col-span-2">{children}</div>;
}

const main =
  "flex w-full cursor-pointer items-start justify-between gap-x-3 p-4 text-left outline-none after:absolute after:inset-0 after:rounded-xl focus-visible:after:outline-[3px] focus-visible:after:-outline-offset-[3px] focus-visible:after:outline-accent/60 disabled:cursor-default";

const arrow =
  "mt-0.5 size-3.5 shrink-0 text-ink-faint transition-[color,translate] duration-200 group-has-[[data-main]:hover]/card:translate-x-0.5 group-has-[[data-main]:hover]/card:text-ink motion-reduce:transition-none";

export function LinkCard({
  title,
  description,
  art,
  secondary,
  testId,
  ...target
}: {
  title: string;
  description?: ReactNode;
  art?: ReactNode;
  secondary?: ReactNode;
  testId?: string;
} & (
  | { to: string }
  | { href: string }
  | { onClick: () => void; loading?: boolean }
  | { state: "done" | "waiting" }
)) {
  const state = "state" in target ? target.state : undefined;
  const loading = state === "waiting" || ("loading" in target && target.loading === true);
  const Arrow = "href" in target ? ArrowUpRightIcon : ArrowRightIcon;
  const content = (
    <>
      <span className="min-w-0">
        <span className={cardTitle}>{title}</span>
        {description && <span className={cardDescription}>{description}</span>}
      </span>
      {loading ? (
        <LoadingSpinner className="mt-0.5 size-3.5 text-ink-muted" />
      ) : state === "done" ? (
        <CheckIcon weight="bold" className="mt-0.5 size-3.5 shrink-0 text-accent-ink" />
      ) : (
        <Arrow weight="bold" className={arrow} />
      )}
    </>
  );

  return (
    <div className={cx("group/card", cardShell, !art && "min-h-0")}>
      <span
        aria-hidden
        className={cx(
          cardGlow,
          "transition-opacity duration-300 group-has-[[data-main]:hover]/card:opacity-100",
        )}
      />
      {"state" in target ? (
        <div className="flex w-full items-start justify-between gap-x-3 p-4" data-testid={testId}>
          {content}
        </div>
      ) : "to" in target ? (
        <Link to={target.to} className={main} data-main data-testid={testId}>
          {content}
        </Link>
      ) : "href" in target ? (
        <a
          href={target.href}
          target="_blank"
          rel="noopener noreferrer"
          className={main}
          data-main
          data-testid={testId}
        >
          {content}
        </a>
      ) : (
        <button
          type="button"
          onClick={target.onClick}
          disabled={loading}
          className={main}
          data-main
          data-testid={testId}
        >
          {content}
        </button>
      )}
      {(art || secondary) && (
        <div className="mt-auto flex items-end">
          {secondary && (
            <div className="relative z-10 max-w-full shrink-0 px-1.5 pb-2">{secondary}</div>
          )}
          {art && (
            <span
              aria-hidden
              className={cx(
                cardArt,
                "transition-transform duration-300 ease-[cubic-bezier(0.2,0.8,0.2,1)] group-has-[[data-main]:hover]/card:-translate-x-1 group-has-[[data-main]:hover]/card:-translate-y-1 motion-reduce:transition-none sm:group-only/card:w-[44%]",
                secondary && "w-[44%]",
              )}
            >
              {art}
            </span>
          )}
        </div>
      )}
    </div>
  );
}
