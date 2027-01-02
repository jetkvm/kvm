import {
  type FC,
  Fragment,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";

import { cx } from "@/cva.config";
import { FluidHighlight } from "@components/FluidHighlight";

export interface MenuItem {
  id: string;
  label: string;
  description?: string;
  section?: string;
  icon?: FC<{ className?: string }>;
  signal?: "on" | "live";
  disabled?: boolean;
  onSelect: () => void;
}

export interface MenuTriggerProps {
  ref: (element: HTMLButtonElement | null) => void;
  onClick: () => void;
  "aria-expanded": boolean;
  "aria-haspopup": "menu";
}

const GAP = 8;

export function Menu({
  label,
  items,
  align = "start",
  anchorRef,
  onOpenChange,
  trigger,
}: {
  label: string;
  items: MenuItem[];
  align?: "start" | "end";
  anchorRef?: Ref<HTMLButtonElement>;
  onOpenChange?: (open: boolean) => void;
  trigger: (props: MenuTriggerProps) => ReactNode;
}) {
  const button = useRef<HTMLButtonElement | null>(null);
  const panel = useRef<HTMLDivElement>(null);
  const rows = useRef<(HTMLButtonElement | null)[]>([]);
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(-1);
  const notify = useRef(onOpenChange);
  notify.current = onOpenChange;
  const shown = useRef(open);
  shown.current = open;
  const pressed = useRef(new Set<string>());

  useEffect(
    () => () => {
      if (shown.current) notify.current?.(false);
    },
    [],
  );

  const change = (next: boolean) => {
    setOpen(next);
    notify.current?.(next);
  };

  const setButton = (element: HTMLButtonElement | null) => {
    button.current = element;
    if (typeof anchorRef === "function") anchorRef(element);
    else if (anchorRef) anchorRef.current = element;
  };

  useLayoutEffect(() => {
    if (!open) return;
    const place = () => {
      const anchor = button.current?.getBoundingClientRect();
      const menu = panel.current;
      if (!anchor || !menu) return;
      const room = window.innerWidth - menu.offsetWidth - GAP;
      const left = align === "end" ? anchor.right - menu.offsetWidth : anchor.left;
      menu.style.left = `${Math.max(GAP, Math.min(left, room))}px`;
      menu.style.top = `${anchor.bottom + GAP}px`;
      menu.style.maxHeight = `${window.innerHeight - anchor.bottom - GAP * 2}px`;
    };
    place();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [open, align]);

  useEffect(() => {
    if (!open) return;
    setActive(-1);
    panel.current?.focus({ preventScroll: true });
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (panel.current?.contains(target) || button.current?.contains(target)) return;
      setOpen(false);
      notify.current?.(false);
    };
    document.addEventListener("pointerdown", onPointerDown, true);
    return () => document.removeEventListener("pointerdown", onPointerDown, true);
  }, [open]);

  const focusRow = (index: number, step: number) => {
    let next = (index + items.length) % items.length;
    for (let tries = 0; tries < items.length && items[next].disabled; tries++) {
      next = (next + step + items.length) % items.length;
    }
    if (items[next].disabled) return;
    setActive(next);
    rows.current[next]?.focus();
  };

  const point = (index: number) => {
    if (index === active) return;
    setActive(index);
    const row = index < 0 || items[index].disabled ? panel.current : rows.current[index];
    row?.focus({ preventScroll: true });
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === "ArrowDown") focusRow(active + 1, 1);
    else if (event.key === "ArrowUp") focusRow(active < 0 ? -1 : active - 1, -1);
    else if (event.key === "Home") focusRow(0, 1);
    else if (event.key === "End") focusRow(-1, -1);
    else if (event.key === "Escape" || event.key === "Tab") {
      change(false);
      button.current?.focus();
    } else return;
    event.preventDefault();
    event.stopPropagation();
  };

  return (
    <span
      className="contents"
      onKeyUp={e => {
        if (pressed.current.delete(e.code)) e.stopPropagation();
      }}
      onKeyDown={e => {
        if (!e.repeat) pressed.current.add(e.code);
        e.stopPropagation();
      }}
    >
      {trigger({
        ref: setButton,
        onClick: () => change(!open),
        "aria-expanded": open,
        "aria-haspopup": "menu",
      })}
      {open &&
        createPortal(
          <div
            ref={panel}
            role="menu"
            aria-label={label}
            tabIndex={-1}
            className="fixed top-0 left-0 z-20 min-w-48 animate-appear overflow-y-auto rounded-xl bg-column p-1 shadow-panel outline-none motion-reduce:animate-none"
            onKeyDown={onKeyDown}
            onPointerLeave={() => point(-1)}
          >
            <div className="relative">
              <FluidHighlight className="inset-x-0" />
              {items.map((item, index) => {
                const starts = index === 0 || items[index - 1].section !== item.section;
                return (
                  <Fragment key={item.id}>
                    {starts && index > 0 && <div aria-hidden className="-mx-1 my-1 h-px bg-line" />}
                    {starts && item.section && (
                      <div className="px-2 pt-1.5 pb-1 text-[11px] leading-4 font-medium text-ink-subtle">
                        {item.section}
                      </div>
                    )}
                    <button
                      ref={element => {
                        rows.current[index] = element;
                      }}
                      type="button"
                      role="menuitem"
                      aria-description={item.description}
                      tabIndex={-1}
                      disabled={item.disabled}
                      data-focus={active === index && !item.disabled ? "" : undefined}
                      className="relative flex w-full cursor-default items-center gap-x-2 rounded-md px-2 py-1.5 text-left text-[13px] leading-5 font-medium whitespace-nowrap text-ink outline-none select-none disabled:opacity-50"
                      onPointerMove={() => point(index)}
                      onClick={() => {
                        change(false);
                        item.onSelect();
                      }}
                    >
                      {item.icon && <item.icon className="size-[18px] shrink-0 text-ink-subtle" />}
                      <span className="flex-1">
                        {item.label}
                        {item.description && (
                          <span
                            aria-hidden
                            className="block max-w-56 text-xs font-normal whitespace-normal text-ink-subtle"
                          >
                            {item.description}
                          </span>
                        )}
                      </span>
                      {item.signal && (
                        <span
                          aria-hidden
                          className={cx(
                            "ml-4 size-1.5 shrink-0 rounded-full",
                            item.signal === "live" ? "bg-danger" : "bg-accent",
                          )}
                        />
                      )}
                    </button>
                  </Fragment>
                );
              })}
            </div>
          </div>,
          document.body,
        )}
    </span>
  );
}
