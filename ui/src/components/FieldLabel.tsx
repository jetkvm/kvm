import React from "react";

interface Props {
  label: string | React.ReactNode;
  id?: string;
  as?: "label" | "span";
  description?: string | React.ReactNode | null;
}
export default function FieldLabel({ label, id, as = "label", description }: Props) {
  if (as === "label") {
    return (
      <label
        htmlFor={id}
        className="flex flex-col text-left font-display text-[13px] leading-snug font-medium text-ink select-none"
      >
        {label}
        {description && (
          <span className="mb-0.5 text-[13px] font-normal text-ink-subtle">{description}</span>
        )}
      </label>
    );
  }
  return (
    <div className="flex flex-col select-none">
      <span className="font-display text-[13px] leading-snug font-medium text-ink">{label}</span>
      {description && (
        <span className="mb-0.5 text-[13px] font-normal text-ink-subtle">{description}</span>
      )}
    </div>
  );
}
