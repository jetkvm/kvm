import {
  Combobox as HeadlessCombobox,
  ComboboxInput,
  ComboboxOption,
  ComboboxOptions,
} from "@headlessui/react";
import clsx from "clsx";
import { type ReactNode, useRef } from "react";

import { cva } from "@/cva.config";
import { FluidHighlight } from "@components/FluidHighlight";
import { m } from "@localizations/messages.js";

export interface ComboboxOption {
  value: string;
  label: string;
  icon?: ReactNode;
}

const sizes = {
  XS: "h-7 rounded-md pl-2.5 pr-8 text-xs",
  SM: "h-9 rounded-lg pl-3 pr-8 text-[13px]",
  MD: "h-10 rounded-lg pl-3.5 pr-10 text-sm",
} as const;

const comboboxVariants = cva({
  variants: { size: sizes },
});

type BaseProps = React.ComponentProps<typeof HeadlessCombobox>;

interface ComboboxProps extends Omit<BaseProps, "displayValue"> {
  displayValue: (option: ComboboxOption) => string;
  onInputChange: (option: string) => void;
  options: () => ComboboxOption[];
  placeholder?: string;
  emptyMessage?: string | null;
  size?: keyof typeof sizes;
  disabledMessage?: string;
}

export function Combobox({
  onInputChange,
  displayValue,
  options,
  disabled = false,
  placeholder = m.search_placeholder(),
  emptyMessage = m.no_results_found(),
  size = "MD",
  onChange,
  disabledMessage = m.input_disabled(),
  ...otherProps
}: ComboboxProps) {
  const inputRef = useRef<HTMLInputElement>(null);
  const classes = comboboxVariants({ size });

  return (
    <HeadlessCombobox onChange={onChange} {...otherProps}>
      {() => (
        <>
          <ComboboxInput
            ref={inputRef}
            className={clsx(
              classes,
              "block w-full border-0 bg-control py-0 font-medium text-ink shadow-xs ring-1 ring-line-strong outline-0 transition duration-200 ease-out ring-inset placeholder:font-normal placeholder:text-ink-faint",
              "hover:bg-surface",
              "focus:ring-[1.5px] focus:ring-accent/60",
              disabled && "pointer-events-none bg-surface text-ink-faint select-none",
            )}
            placeholder={disabled ? disabledMessage : placeholder}
            displayValue={displayValue}
            onChange={event => onInputChange(event.target.value)}
            disabled={disabled}
          />

          {options().length > 0 && (
            <ComboboxOptions
              anchor={{ to: "bottom start", gap: 4, padding: 8 }}
              modal={false}
              className="hide-scrollbar z-100 w-(--input-width) overflow-auto overscroll-contain rounded-lg bg-column p-1 text-[13px] shadow-lg ring-1 ring-line [--anchor-max-height:19rem]"
            >
              <FluidHighlight />
              {options().map(option => (
                <ComboboxOption
                  key={option.value}
                  value={option}
                  className={clsx(
                    "relative flex cursor-default items-center gap-x-2 rounded-md px-2.5 py-1.5 text-ink-muted select-none",
                    "hover:text-ink data-focus:text-ink",
                    "[&>svg]:size-4 [&>svg]:shrink-0",
                  )}
                >
                  {option.icon}
                  <span className="min-w-0 truncate">{option.label}</span>
                </ComboboxOption>
              ))}
            </ComboboxOptions>
          )}

          {options().length === 0 && emptyMessage && inputRef.current?.value && (
            <div className="absolute left-0 z-100 mt-1 w-full rounded-lg bg-column px-3.5 py-2 text-[13px] shadow-lg ring-1 ring-line">
              <div className="text-ink-subtle">{emptyMessage}</div>
            </div>
          )}
        </>
      )}
    </HeadlessCombobox>
  );
}
