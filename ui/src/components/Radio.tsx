import { forwardRef, type JSX } from "react";

import { cx } from "@/cva.config";

type RadioProps = Omit<JSX.IntrinsicElements["input"], "size" | "type">;

const Radio = forwardRef<HTMLInputElement, RadioProps>(function Radio(
  { className, ...props },
  ref,
) {
  return (
    <input
      ref={ref}
      {...props}
      type="radio"
      className={cx(
        "form-radio block cursor-pointer border-line-strong bg-control text-accent shadow-xs transition-colors",
        "hover:border-ink-faint",
        "focus:ring-2 focus:ring-accent/40 focus:ring-offset-0 focus:outline-hidden",
        "disabled:pointer-events-none disabled:opacity-40",
        "size-[18px]",
        className,
      )}
    />
  );
});

export default Radio;
