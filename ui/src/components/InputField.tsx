import React, { forwardRef, JSX, type Ref, useId } from "react";
import clsx from "clsx";

import FieldLabel from "@components/FieldLabel";
import { cva } from "@/cva.config";

const sizes = {
  XS: "h-7 px-2.5 text-xs",
  SM: "h-9 px-3 text-[13px]",
  MD: "h-10 px-3.5 text-sm",
  LG: "h-12 px-4 text-base",
};

const inputVariants = cva({
  variants: { size: sizes },
});

type InputFieldProps = {
  size?: keyof typeof sizes;
  TrailingElm?: React.ReactNode;
  LeadingElm?: React.ReactNode;
  error?: string | null;
} & Omit<JSX.IntrinsicElements["input"], "size">;

type InputFieldWithLabelProps = InputFieldProps & {
  label: React.ReactNode;
  description?: React.ReactNode | string | null;
};

const InputField = forwardRef<HTMLInputElement, InputFieldProps>(function InputField(
  { LeadingElm, TrailingElm, className, size = "MD", error, ...props },
  ref,
) {
  const sizeClasses = inputVariants({ size });
  return (
    <>
      <div
        className={clsx(
          "relative flex w-full overflow-hidden rounded-lg bg-control ring-1 ring-line-strong transition-shadow duration-150 ring-inset",
          "[&:has(:user-invalid)]:ring-[1.5px] [&:has(:user-invalid)]:ring-danger",
          "focus-within:ring-[1.5px] focus-within:ring-accent/60",
          "disabled-within:pointer-events-none disabled-within:bg-surface disabled-within:text-ink-faint disabled-within:select-none",
        )}
      >
        {LeadingElm && (
          <div
            className={clsx(
              "pointer-events-none flex items-center border-r border-r-line pr-2 pl-3",
            )}
          >
            {LeadingElm}
          </div>
        )}
        <input
          ref={ref}
          className={clsx(
            sizeClasses,
            TrailingElm ? "pr-2" : "",
            className,
            "block min-w-0 flex-1 border-0 bg-transparent leading-none text-ink placeholder:text-ink-faint focus:ring-0 disabled:text-ink-faint",
          )}
          {...props}
        />
        {TrailingElm && (
          <div className="pointer-events-none flex items-center pr-3">{TrailingElm}</div>
        )}
      </div>
      {error && <FieldError error={error} />}
    </>
  );
});
InputField.displayName = "InputField";

const InputFieldWithLabel = forwardRef<HTMLInputElement, InputFieldWithLabelProps>(
  function InputFieldWithLabel({ label, description, id, ...props }, ref: Ref<HTMLInputElement>) {
    const ownId = useId();
    const fieldId = id ?? ownId;
    return (
      <div className="w-full space-y-1">
        {(label || description) && (
          <FieldLabel label={label} id={fieldId} description={description} />
        )}
        <InputField ref={ref as never} id={fieldId} {...props} />
      </div>
    );
  },
);
InputFieldWithLabel.displayName = "InputFieldWithLabel";

export default InputField;
export { InputFieldWithLabel };

export function FieldError({ error }: { error: string | React.ReactNode }) {
  return <div className="mt-[6px] text-[13px] leading-normal text-danger-ink">{error}</div>;
}
