import { Radio, RadioGroup } from "@headlessui/react";
import type { ReactNode } from "react";

export function RadioThumbs<T extends string>({
  label,
  value,
  onChange,
  children,
}: {
  label: string;
  value: T;
  onChange: (value: T) => void;
  children: ReactNode;
}) {
  return (
    <RadioGroup
      aria-label={label}
      value={value}
      onChange={onChange}
      className="flex flex-wrap gap-x-2 gap-y-3"
    >
      {children}
    </RadioGroup>
  );
}

export function RadioThumb<T extends string>({
  value,
  title,
  children,
}: {
  value: T;
  title: string;
  children: ReactNode;
}) {
  return (
    <Radio
      value={value}
      className="group/thumb flex w-14 cursor-pointer flex-col items-center gap-y-1.5 outline-none select-none"
    >
      <span className="block h-9 w-full overflow-hidden rounded-md ring-1 ring-line-strong outline-2 outline-offset-2 outline-transparent transition-[outline-color,translate] duration-200 group-data-checked/thumb:outline-accent group-data-focus/thumb:outline-accent/60 group-data-hover/thumb:-translate-y-px motion-reduce:transition-none">
        {children}
      </span>
      <span className="text-[11px] leading-none text-ink-subtle transition-colors group-data-checked/thumb:font-medium group-data-checked/thumb:text-ink">
        {title}
      </span>
    </Radio>
  );
}
