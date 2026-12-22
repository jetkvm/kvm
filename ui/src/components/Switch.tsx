import { forwardRef, type JSX } from "react";

import { cx } from "@/cva.config";

type SwitchProps = Omit<JSX.IntrinsicElements["input"], "size" | "type" | "role">;

const Switch = forwardRef<HTMLInputElement, SwitchProps>(function Switch(
  { className, ...props },
  ref,
) {
  return (
    <input
      ref={ref}
      {...props}
      type="checkbox"
      role="switch"
      className={cx(
        "relative block h-[22px] w-[38px] shrink-0 cursor-pointer appearance-none rounded-full border-0 bg-surface-strong bg-none shadow-[inset_0_0_0_1px_var(--color-line-strong)] transition-colors duration-200",
        "before:absolute before:top-0.5 before:left-0.5 before:size-[18px] before:rounded-full before:bg-white before:shadow-[0_1px_2px_rgb(15_23_42/0.3)] before:transition-transform before:duration-200 before:ease-out",
        "checked:bg-accent checked:bg-none checked:shadow-none checked:before:translate-x-4",
        "hover:bg-line-strong checked:hover:bg-accent checked:focus:bg-accent",
        "focus:ring-0 focus:ring-offset-0 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent",
        "disabled:pointer-events-none disabled:opacity-40",
        "motion-reduce:transition-none motion-reduce:before:transition-none",
        className,
      )}
    />
  );
});
Switch.displayName = "Switch";

export default Switch;
