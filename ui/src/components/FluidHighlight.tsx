import { useLayoutEffect, useRef } from "react";

import { cx } from "@/cva.config";

export function FluidHighlight({
  attribute = "data-focus",
  className,
}: {
  attribute?: string;
  className?: string;
}) {
  const ref = useRef<HTMLSpanElement>(null);

  useLayoutEffect(() => {
    const mark = ref.current;
    const list = mark?.parentElement;
    if (!mark || !list) return;
    let last: Element | null = null;
    let hide: number | undefined;

    const sync = () => {
      const item = list.querySelector<HTMLElement>(`[${attribute}]`);
      window.clearTimeout(hide);
      if (!item) {
        hide = window.setTimeout(() => {
          last = null;
          mark.style.opacity = "0";
        }, 60);
        return;
      }
      const slides = last !== null;
      mark.style.transitionProperty = slides ? "transform, height, opacity" : "opacity";
      mark.style.height = `${item.offsetHeight}px`;
      mark.style.transform = `translate3d(0, ${item.offsetTop}px, 0)`;
      mark.style.opacity = "1";
      last = item;
    };

    sync();
    const observer = new MutationObserver(sync);
    observer.observe(list, {
      attributes: true,
      attributeFilter: [attribute],
      childList: true,
      subtree: true,
    });
    const resizer = new ResizeObserver(sync);
    resizer.observe(list);
    return () => {
      observer.disconnect();
      resizer.disconnect();
      window.clearTimeout(hide);
    };
  }, [attribute]);

  return (
    <span
      ref={ref}
      aria-hidden
      className={cx(
        "pointer-events-none absolute inset-x-1 top-0 rounded-md bg-surface-strong/70 opacity-0",
        "duration-150 ease-[cubic-bezier(0.2,0.8,0.2,1)] will-change-transform motion-reduce:transition-none",
        className,
      )}
    />
  );
}
