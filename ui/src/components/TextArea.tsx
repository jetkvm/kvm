import React, { JSX, useId } from "react";
import clsx from "clsx";

import FieldLabel from "@components/FieldLabel";
import { FieldError } from "@components/InputField";
import { cx } from "@/cva.config";

type TextAreaProps = JSX.IntrinsicElements["textarea"];

const TextArea = React.forwardRef<HTMLTextAreaElement, TextAreaProps>(
  function TextArea(props, ref) {
    return (
      <div
        className={cx(
          "relative w-full rounded-lg bg-control ring-1 ring-line-strong transition-shadow duration-150 ring-inset",
          "invalid-within:ring-[1.5px] invalid-within:ring-danger",
          "focus-within:ring-[1.5px] focus-within:ring-accent/60",
        )}
      >
        <textarea
          ref={ref}
          {...props}
          className={clsx(
            "block w-full rounded-lg border-transparent bg-transparent px-3.5 py-2.5 text-ink placeholder:text-ink-faint focus:border-transparent focus:ring-0 disabled:pointer-events-none disabled:bg-surface disabled:text-ink-faint disabled:select-none sm:text-sm",
            props.className,
          )}
        />
      </div>
    );
  },
);

type TextAreaWithLabelProps = {
  label: string | React.ReactNode;
  id?: string;
  description?: string;
  error?: string | null;
} & React.ComponentProps<typeof TextArea>;

export const TextAreaWithLabel = React.forwardRef<HTMLTextAreaElement, TextAreaWithLabelProps>(
  function TextAreaWithLabel({ label, error, id, description, ...props }, ref) {
    const ownId = useId();
    const fieldId = id ?? ownId;
    return (
      <div className="space-y-1">
        <FieldLabel label={label} id={fieldId} description={description} />
        <TextArea ref={ref} id={fieldId} {...props} />
        {error && <FieldError error={error} />}
      </div>
    );
  },
);

export default TextArea;
