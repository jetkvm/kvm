import { type ComponentType, type CSSProperties, useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router";
import { CaretRightIcon } from "@phosphor-icons/react/CaretRight";

import { cx } from "@/cva.config";
import { FluidHighlight } from "@components/FluidHighlight";
import { SiHomeassistant } from "@components/Icons";
import type { SettingsPanelLink } from "@components/SettingsPanels";

type Glyph = ComponentType<{ className?: string }>;

const SUBMENU_ROW_PX = 28;
const SUBMENU_MARGIN_PX = 10;
const SUBMENU_MS = 260;

export interface SettingsDestination {
  to: string;
  label: string;
  icon: Glyph;
  openIcon?: Glyph;
  image?: string;
  detail?: string;
  notice?: string;
  disabled?: boolean;
}

export function SettingsDestinationTile({ destination }: { destination: SettingsDestination }) {
  const Icon = destination.openIcon ?? destination.icon;
  return (
    <span className="grid size-9 shrink-0 place-items-center rounded-[9px] bg-surface dark:bg-surface-strong">
      {destination.image ? (
        <img src={destination.image} alt="" className="size-8 object-contain" />
      ) : (
        <Icon className="size-5 text-accent-ink" />
      )}
    </span>
  );
}

export function SettingsSidebar({
  clusters,
  active: route,
  panels,
  list,
}: {
  clusters: SettingsDestination[][];
  active: string | undefined;
  panels: Record<string, SettingsPanelLink[]>;
  list?: boolean;
}) {
  const [searchParams] = useSearchParams();
  const [pending, setPending] = useState<{ to: string; from: string | undefined } | null>(null);
  const active = list ? undefined : pending && pending.from === route ? pending.to : route;

  const order = clusters.flat().map(destination => destination.to);
  const sectionsOf = (to: string | null | undefined) =>
    to && (panels[to]?.length ?? 0) > 1 ? panels[to] : [];
  const submenuHeight = (to: string | null) =>
    sectionsOf(to).length * SUBMENU_ROW_PX + SUBMENU_MARGIN_PX;
  const shown = active && sectionsOf(active).length > 0 ? active : null;
  const [motion, setMotion] = useState<{
    shown: string | null;
    opening: string | null;
    closing: string | null;
  }>({ shown, opening: null, closing: null });
  if (motion.shown !== shown) {
    const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    setMotion({
      shown,
      opening: still ? null : shown,
      closing: still ? null : motion.shown,
    });
  }
  const moving = motion.opening !== null || motion.closing !== null;

  useEffect(() => {
    if (!moving) return;
    const timer = setTimeout(
      () => setMotion(current => ({ ...current, opening: null, closing: null })),
      SUBMENU_MS + 20,
    );
    return () => clearTimeout(timer);
  }, [moving, motion.shown]);

  useEffect(() => {
    if (!pending) return;
    const timer = setTimeout(() => setPending(null), 600);
    return () => clearTimeout(timer);
  }, [pending]);

  return (
    <div className="space-y-3 px-2.5 pb-5">
      {clusters.map(cluster => (
        <ul key={cluster[0].to} className="space-y-[3px]">
          {cluster.map(destination => {
            const open = destination.to === active;
            const Icon = open ? (destination.openIcon ?? destination.icon) : destination.icon;
            const sections = sectionsOf(destination.to);
            const position = order.indexOf(destination.to);
            const pushed = motion.opening !== null && position > order.indexOf(motion.opening);
            const pulled = motion.closing !== null && position > order.indexOf(motion.closing);
            const opening = motion.opening === destination.to;
            const closing = motion.closing === destination.to;
            const expanded = shown === destination.to;
            const selected =
              (destination.to === route &&
                sections.find(({ id }) => id === searchParams.get("panel"))) ||
              sections[0];
            return (
              <li
                key={destination.to}
                className={cx((pushed || pulled) && "submenu-motion")}
                style={
                  pushed || pulled
                    ? ({
                        animationName: [pushed && "submenuPush", pulled && "submenuPull"]
                          .filter(Boolean)
                          .join(", "),
                        "--submenu-push": `${submenuHeight(motion.opening)}px`,
                        "--submenu-pull": `${submenuHeight(motion.closing)}px`,
                      } as CSSProperties)
                    : undefined
                }
              >
                <Link
                  to={destination.to}
                  aria-current={open ? "page" : undefined}
                  aria-disabled={destination.disabled || undefined}
                  tabIndex={destination.disabled ? -1 : undefined}
                  onClick={event => {
                    if (list || event.metaKey || event.ctrlKey || event.shiftKey) return;
                    setPending({ to: destination.to, from: route });
                  }}
                  className={cx(
                    "group relative isolate flex min-h-11 w-full items-center gap-2.5 rounded-lg px-2 text-[15px] leading-5 outline-none select-none md:min-h-[34px] md:text-[13px]",
                    "transition-colors duration-150 hover:bg-surface-strong dark:hover:bg-surface-strong/60",
                    "focus-visible:outline-[3px] focus-visible:outline-offset-[-3px] focus-visible:outline-accent/60",
                    destination.image && "py-2",
                    open || destination.image
                      ? "font-medium text-ink"
                      : "text-ink-muted hover:text-ink",
                    destination.disabled && "pointer-events-none opacity-40",
                  )}
                >
                  <span
                    aria-hidden
                    className={cx(
                      "absolute inset-0 -z-10 rounded-lg bg-column shadow-[0_0_0_0.5px_var(--color-line-strong),0_1px_2px_rgb(15_23_42/0.1)] transition-opacity duration-200 dark:bg-surface-strong",
                      open ? "opacity-100" : "opacity-0",
                    )}
                  />
                  {destination.image ? (
                    <span className="grid size-9 shrink-0 place-items-center rounded-[9px] bg-surface-strong">
                      <img src={destination.image} alt="" className="size-8 object-contain" />
                    </span>
                  ) : (
                    <Icon
                      className={cx(
                        "size-[17px] shrink-0 transition-colors",
                        open ? "text-accent-ink" : "text-ink-subtle group-hover:text-ink",
                      )}
                    />
                  )}
                  <span className="min-w-0 flex-1">
                    <span className="block truncate">{destination.label}</span>
                    {destination.notice ? (
                      <span className="flex items-center gap-x-1.5 text-[13px] leading-[18px] text-accent-ink md:text-[11px] md:leading-4">
                        <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-accent" />
                        <span className="truncate">{destination.notice}</span>
                      </span>
                    ) : (
                      destination.detail && (
                        <span className="block truncate text-[13px] leading-[18px] font-normal text-ink-subtle tabular-nums md:text-[11px] md:leading-4">
                          {destination.detail}
                        </span>
                      )
                    )}
                  </span>
                  <CaretRightIcon className="size-4 shrink-0 text-ink-faint md:hidden" />
                </Link>
                {sections.length > 0 && (
                  <div
                    inert={!expanded}
                    className={cx("hidden overflow-hidden", (expanded || closing) && "md:block")}
                  >
                    <div
                      className="overflow-hidden submenu-motion"
                      style={{
                        animationName: opening
                          ? "submenuOuterIn"
                          : closing
                            ? "submenuOuterOut"
                            : undefined,
                      }}
                    >
                      <div
                        className="flow-root submenu-motion"
                        style={{
                          animationName: opening
                            ? "submenuInnerIn"
                            : closing
                              ? "submenuInnerOut"
                              : undefined,
                        }}
                      >
                        <div className="relative mt-1 mb-1.5 ml-4">
                          <FluidHighlight
                            attribute="data-panel-selected"
                            className="right-auto! left-0! z-10 w-[1.5px] rounded-none! bg-accent-ink! duration-300"
                          />
                          <ul>
                            {sections.map(({ id, label }, index) => (
                              <li
                                key={id}
                                style={{
                                  transitionDelay: expanded ? `${40 + index * 30}ms` : "0ms",
                                }}
                                className={cx(
                                  "transition-opacity motion-reduce:transition-none",
                                  expanded
                                    ? "opacity-100 duration-200 starting:opacity-0"
                                    : "opacity-0 duration-100",
                                )}
                              >
                                <Link
                                  to={
                                    index === 0 ? destination.to : `${destination.to}?panel=${id}`
                                  }
                                  replace
                                  data-panel-selected={id === selected.id ? "" : undefined}
                                  aria-current={id === selected.id ? "true" : undefined}
                                  className={cx(
                                    "relative isolate flex h-7 items-center border-l-[1.5px] border-line pl-[17.5px] text-[12.5px] leading-5 whitespace-nowrap outline-none select-none",
                                    "before:absolute before:inset-y-0 before:right-0 before:left-[7.5px] before:-z-10 before:rounded-md before:bg-surface-strong before:opacity-0 before:transition-opacity before:duration-150 hover:before:opacity-100 dark:before:bg-surface-strong/60",
                                    "transition-colors duration-150 focus-visible:text-accent-ink",
                                    id === selected.id
                                      ? "font-medium text-ink"
                                      : "text-ink-muted hover:text-ink",
                                  )}
                                >
                                  {id === "home-assistant" && (
                                    <SiHomeassistant
                                      aria-hidden
                                      className={cx(
                                        "mr-1.5 size-3 shrink-0 transition-colors duration-300",
                                        id === selected.id ? "text-[#18bcf2]" : "text-ink-faint",
                                      )}
                                    />
                                  )}
                                  {label}
                                </Link>
                              </li>
                            ))}
                          </ul>
                        </div>
                      </div>
                    </div>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      ))}
    </div>
  );
}
