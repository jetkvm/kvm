import type { Ref } from "react";
import React, { forwardRef, JSX } from "react";
import clsx from "clsx";

import FieldLabel from "@components/FieldLabel";
import { cva, cx } from "@/cva.config";

const sizes = {
  SM: "size-4",
  MD: "size-[18px]",
};

const checkboxVariants = cva({
  base: cx(
    "form-checkbox block cursor-pointer rounded-[5px] border-line-strong bg-control text-accent shadow-xs transition-colors",
    "hover:border-ink-faint",
    "focus:ring-2 focus:ring-accent/40 focus:ring-offset-0 focus:outline-hidden",
    "disabled:pointer-events-none disabled:opacity-40",
  ),
  variants: { size: sizes },
});

type CheckBoxProps = {
  size?: keyof typeof sizes;
} & Omit<JSX.IntrinsicElements["input"], "size" | "type">;

const Checkbox = forwardRef<HTMLInputElement, CheckBoxProps>(function Checkbox(
  { size = "MD", className, ...props },
  ref,
) {
  const classes = checkboxVariants({ size });
  return <input ref={ref} {...props} type="checkbox" className={clsx(classes, className)} />;
});
Checkbox.displayName = "Checkbox";

type CheckboxWithLabelProps = Pick<
  React.ComponentProps<typeof FieldLabel>,
  "label" | "description"
> &
  CheckBoxProps;

const CheckboxWithLabel = forwardRef<HTMLInputElement, CheckboxWithLabelProps>(
  function CheckboxWithLabel({ label, description, ...props }, ref: Ref<HTMLInputElement>) {
    return (
      <label className="inline-flex shrink-0 items-center justify-between gap-x-2">
        <Checkbox ref={ref as never} {...props} />
        <div className="max-w-md">
          <FieldLabel label={label} description={description} as="span" />
        </div>
      </label>
    );
  },
);
CheckboxWithLabel.displayName = "CheckboxWithLabel";

export default Checkbox;
export { CheckboxWithLabel, Checkbox };
