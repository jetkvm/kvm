import { Listbox, ListboxButton, ListboxOption, ListboxOptions } from "@headlessui/react";
import { CaretUpDownIcon } from "@phosphor-icons/react/CaretUpDown";
import { CheckIcon } from "@phosphor-icons/react/Check";
import { useEffect, useId, useRef, type ReactNode } from "react";

import { cx } from "@/cva.config";
import FieldLabel from "@components/FieldLabel";
import { FluidHighlight } from "@components/FluidHighlight";
import { FieldError } from "@components/InputField";

export interface SelectOption {
  value: string;
  label: string;
  disabled?: boolean;
}

export const controlSizes = {
  XS: "h-7 gap-1 rounded-md pr-1.5 pl-2.5 text-xs",
  SM: "h-9 gap-1.5 rounded-lg pr-2 pl-3 text-[13px]",
  MD: "h-10 gap-2 rounded-lg pr-2.5 pl-3.5 text-sm",
  LG: "h-12 gap-2 rounded-lg pr-3 pl-4 text-base",
};

export const optionSizes = {
  XS: "min-h-7 gap-1 pr-0.5 pl-1.5 text-xs",
  SM: "min-h-8 gap-1.5 pr-1 pl-2 text-[13px]",
  MD: "min-h-8 gap-2 pr-1.5 pl-2.5 text-[13px]",
  LG: "min-h-9 gap-2 pr-2 pl-3 text-sm",
};

export type SelectSize = keyof typeof controlSizes;

export const controlShell = cx(
  "max-w-full bg-control font-medium text-ink shadow-xs ring-1 ring-line-strong outline-0 transition-[background-color,box-shadow,scale] duration-150 ease-out ring-inset",
  "hover:bg-surface motion-reduce:transition-none",
);

export const menuPanel = cx(
  "z-50 min-w-(--button-width) origin-top-left rounded-xl bg-column p-1 shadow-panel outline-none [--anchor-max-height:19rem]",
  "overscroll-contain data-[anchor^=top]:origin-bottom-left",
  "transition-[opacity,scale] duration-150 ease-[cubic-bezier(0.23,1,0.32,1)]",
  "data-closed:scale-[0.97] data-closed:opacity-0",
  "data-leave:duration-100 data-leave:ease-out data-leave:data-closed:scale-100",
  "motion-reduce:transition-none",
);

export const menuOption = cx(
  "group/option relative flex cursor-pointer items-center justify-between rounded-md py-1 font-medium text-ink select-none",
  "data-disabled:cursor-default data-disabled:text-ink-faint",
);

interface SelectProps {
  value: string;
  onChange?: (value: string) => void;
  options: SelectOption[];
  size?: SelectSize;
  label?: ReactNode;
  description?: ReactNode;
  error?: string;
  fullWidth?: boolean;
  disabled?: boolean;
  name?: string;
  id?: string;
  className?: string;
  "aria-label"?: string;
  "data-testid"?: string;
}

export function Select({
  value,
  onChange,
  options,
  size = "MD",
  label,
  description,
  error,
  fullWidth,
  disabled,
  name,
  id,
  className,
  "aria-label": ariaLabel,
  "data-testid": testId,
}: SelectProps) {
  const generatedId = useId();
  const buttonId = id ?? generatedId;
  const selected = options.find(option => option.value === value);
  const buttonRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    const button = buttonRef.current;
    if (!button) return;
    const focusOnly = (event: MouseEvent) => {
      const target = event.target as Element;
      if (target.closest("a, button, input, select, textarea")) return;
      event.preventDefault();
      button.focus({ preventScroll: true });
    };
    const labels = [...button.labels];
    labels.forEach(label => label.addEventListener("click", focusOnly));
    return () => labels.forEach(label => label.removeEventListener("click", focusOnly));
  }, [buttonId]);

  return (
    <div className={cx("space-y-1", fullWidth ? "w-full" : "w-auto", className)}>
      {label && <FieldLabel label={label} id={buttonId} description={description} />}
      <Listbox value={value} onChange={onChange} disabled={disabled}>
        <ListboxButton
          ref={buttonRef}
          id={buttonId}
          name={name}
          role="combobox"
          aria-label={ariaLabel}
          aria-invalid={error ? true : undefined}
          data-testid={testId}
          data-value={value}
          className={cx(
            controlSizes[size],
            controlShell,
            "group/select flex w-full cursor-pointer items-center justify-between select-none data-open:bg-surface",
            "focus-visible:ring-[1.5px] focus-visible:ring-accent/60 data-open:ring-[1.5px] data-open:ring-accent/60",
            "active:scale-[0.985] motion-reduce:active:scale-100",
            "disabled:pointer-events-none disabled:bg-surface disabled:text-ink-faint",
            error && "ring-[1.5px] ring-danger",
          )}
        >
          <span className="grid min-w-0 text-left">
            {options.map(option => (
              <span
                key={option.value}
                aria-hidden
                data-label={option.label}
                className="invisible col-start-1 row-start-1 h-0 truncate after:content-[attr(data-label)]"
              />
            ))}
            <span className="col-start-1 row-start-1 truncate">{selected?.label ?? " "}</span>
          </span>
          <CaretUpDownIcon
            aria-hidden
            className="size-3.5 shrink-0 text-ink-subtle transition-colors group-hover/select:text-ink-muted group-disabled/select:text-ink-faint"
            weight="bold"
          />
        </ListboxButton>
        <ListboxOptions
          anchor={{ to: "bottom start", gap: 4, padding: 8 }}
          transition
          className={menuPanel}
        >
          <FluidHighlight />
          {options.map(option => (
            <ListboxOption
              key={option.value}
              value={option.value}
              disabled={option.disabled}
              data-value={option.value}
              className={cx(optionSizes[size], menuOption)}
            >
              <span className="min-w-0 truncate">{option.label}</span>
              <CheckIcon
                aria-hidden
                className="invisible size-3.5 shrink-0 text-accent-ink group-data-selected/option:visible"
                weight="bold"
              />
            </ListboxOption>
          ))}
        </ListboxOptions>
      </Listbox>
      {error && <FieldError error={error} />}
    </div>
  );
}
