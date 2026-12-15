import { useEffect, useMemo, useRef, useState } from "react";
import {
  Combobox,
  ComboboxButton,
  ComboboxInput,
  ComboboxOption,
  ComboboxOptions,
} from "@headlessui/react";
import { CaretUpDownIcon } from "@phosphor-icons/react/CaretUpDown";
import { CheckIcon } from "@phosphor-icons/react/Check";

import { FluidHighlight } from "@components/FluidHighlight";
import {
  controlShell,
  menuOption,
  menuPanel,
  optionSizes,
  type SelectSize,
} from "@components/Select";
import { cx } from "@/cva.config";
import { timeChoices, timeFormat } from "@/utils/timeOfDay";

const heights = {
  XS: "h-7 rounded-md",
  SM: "h-9 rounded-lg",
  MD: "h-10 rounded-lg",
  LG: "h-12 rounded-lg",
};

const insets = {
  XS: "pr-6 pl-2.5 text-xs",
  SM: "pr-7 pl-3 text-[13px]",
  MD: "pr-8 pl-3.5 text-sm",
  LG: "pr-9 pl-4 text-base",
};

const carets = {
  XS: "w-6 pr-1",
  SM: "w-7 pr-1.5",
  MD: "w-8 pr-2",
  LG: "w-9 pr-2.5",
};

const widest = ["00:00", "10:00", "12:00", "20:00", "22:00", "23:30"];

interface TimeFieldProps {
  value: string;
  onChange: (value: string) => void;
  size?: SelectSize;
  disabled?: boolean;
  locale?: string;
  "aria-label"?: string;
  "data-testid"?: string;
}

function ShowSelected({ open }: { open: boolean }) {
  const ref = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!open) return;
    const frame = requestAnimationFrame(() => {
      const list = ref.current?.parentElement;
      const selected = list?.querySelector<HTMLElement>("[data-selected]");
      if (!list || !selected) return;
      list.scrollTop = selected.offsetTop - (list.clientHeight - selected.offsetHeight) / 2;
    });
    return () => cancelAnimationFrame(frame);
  }, [open]);
  return <span ref={ref} hidden />;
}

export function TimeField({
  value,
  onChange,
  size = "MD",
  disabled,
  locale,
  "aria-label": ariaLabel,
  "data-testid": testId,
}: TimeFieldProps) {
  const [query, setQuery] = useState("");
  const { format, twelveHour } = useMemo(() => timeFormat(locale), [locale]);
  const choices = timeChoices(query, value, format, twelveHour);
  const buttonRef = useRef<HTMLButtonElement>(null);

  return (
    <Combobox
      value={value}
      disabled={disabled}
      onChange={(next: string | null) => {
        if (next && next !== value) onChange(next);
      }}
      onClose={() => setQuery("")}
    >
      {({ open }) => (
        <>
          <span className="group/time relative inline-grid max-w-full tabular-nums">
            {widest.map(time => (
              <span
                key={time}
                aria-hidden
                className={cx(
                  insets[size],
                  "invisible col-start-1 row-start-1 h-0 font-medium whitespace-pre",
                )}
              >
                {format(time)}
              </span>
            ))}
            <ComboboxInput
              aria-label={ariaLabel}
              data-testid={testId}
              data-value={value}
              size={1}
              autoComplete="off"
              spellCheck={false}
              className={cx(
                heights[size],
                insets[size],
                controlShell,
                "col-start-1 row-start-1 block w-full min-w-0 border-0 py-0",
                "focus:ring-[1.5px] focus:ring-accent/60 data-open:bg-surface data-open:ring-[1.5px] data-open:ring-accent/60",
                "disabled:pointer-events-none disabled:bg-surface disabled:text-ink-faint",
              )}
              displayValue={format}
              onChange={event => setQuery(event.target.value)}
              onFocus={event => event.target.select()}
              onClick={() => {
                if (!open) buttonRef.current?.click();
              }}
            />
            <ComboboxButton
              ref={buttonRef}
              aria-hidden
              className={cx(
                carets[size],
                "absolute inset-y-0 right-0 flex cursor-pointer items-center justify-end outline-none disabled:pointer-events-none",
              )}
            >
              <CaretUpDownIcon
                aria-hidden
                className="size-3.5 text-ink-subtle transition-colors group-hover/time:text-ink-muted group-has-disabled/time:text-ink-faint"
                weight="bold"
              />
            </ComboboxButton>
          </span>
          <ComboboxOptions
            anchor={{ to: "bottom start", gap: 4, padding: 8 }}
            transition
            modal={false}
            className={cx(menuPanel, "min-w-(--input-width) tabular-nums empty:invisible")}
          >
            <FluidHighlight />
            <ShowSelected open={open} />
            {choices.map(choice => (
              <ComboboxOption
                key={choice.value}
                value={choice.value}
                data-value={choice.value}
                className={cx(optionSizes[size], menuOption)}
              >
                <span className="whitespace-pre">{choice.label}</span>
                <CheckIcon
                  aria-hidden
                  className="invisible size-3.5 shrink-0 text-accent-ink group-data-selected/option:visible"
                  weight="bold"
                />
              </ComboboxOption>
            ))}
          </ComboboxOptions>
        </>
      )}
    </Combobox>
  );
}
