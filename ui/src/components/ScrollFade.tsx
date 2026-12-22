import { useCallback, useEffect, useState } from "react";

import { cx } from "@/cva.config";

interface ScrollFadeProps {
  target: React.RefObject<HTMLElement | null>;
  className: string;
}

export default function ScrollFade({ target, className }: ScrollFadeProps) {
  const [left, setLeft] = useState(false);
  const [right, setRight] = useState(false);

  const sync = useCallback(() => {
    const element = target.current;
    if (!element) return;
    setLeft(element.scrollLeft > 0);
    setRight(element.scrollLeft < element.scrollWidth - element.clientWidth - 1);
  }, [target]);

  useEffect(sync);

  useEffect(() => {
    const element = target.current;
    if (!element) return;
    const observer = new ResizeObserver(sync);
    observer.observe(element);
    element.addEventListener("scroll", sync, { passive: true });
    return () => {
      observer.disconnect();
      element.removeEventListener("scroll", sync);
    };
  }, [target, sync]);

  const edge = "pointer-events-none absolute inset-y-0 z-10 w-8 transition-opacity duration-300";
  return (
    <>
      <div
        className={cx(edge, "left-0 bg-linear-to-r to-transparent", className, {
          "opacity-0": !left,
        })}
      />
      <div
        className={cx(edge, "right-0 bg-linear-to-l to-transparent", className, {
          "opacity-0": !right,
        })}
      />
    </>
  );
}
