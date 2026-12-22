import { cva, cx } from "@/cva.config";

export const sizes = {
  XS: "h-7 rounded-md px-2.5 text-xs",
  SM: "h-9 rounded-lg px-3 text-[13px]",
  MD: "h-10 rounded-lg px-3.5 text-sm",
  LG: "h-12 rounded-lg px-4 text-base",
  XL: "h-14 rounded-lg px-5 text-base",
};

export const themes = {
  primary: "button-emphasis [--emphasis:var(--color-accent)]",
  danger: "button-emphasis [--emphasis:var(--color-danger)]",
  light: "bg-control text-ink shadow-xs ring-1 ring-line-strong ring-inset group-hover:bg-surface",
  lightDanger:
    "bg-control text-danger-ink shadow-xs ring-1 ring-line-strong ring-inset group-hover:ring-danger/40",
  blank: "text-ink group-hover:bg-line group-aria-[pressed=false]:text-ink-subtle",
  subtle: "text-ink-subtle group-hover:text-ink",
};

export const btnVariants = cva({
  base: cx(
    "shrink-0 items-center justify-center select-none",
    "text-center font-display leading-tight font-medium",
    "transition duration-200 ease-out",
    "group-active:translate-y-px group-active:brightness-95 group-active:duration-75",
    "group-focus-visible:outline-[3px] group-focus-visible:outline-offset-1 group-focus-visible:outline-accent/60",
    "group-disabled:pointer-events-none group-disabled:opacity-50 group-aria-busy:opacity-100!",
  ),

  variants: {
    size: sizes,
    theme: themes,
  },
});

export const iconVariants = cva({
  variants: {
    size: {
      XS: "size-3.5",
      SM: "size-3.5",
      MD: "size-5",
      LG: "size-6",
      XL: "size-6",
    },
    theme: {
      primary: "text-white",
      danger: "text-white",
      light: "text-ink-muted",
      lightDanger: "text-danger-ink",
      blank: "text-ink-muted",
      subtle: "text-ink-subtle",
    },
  },
});
