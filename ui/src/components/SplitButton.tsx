import React from "react";
import { Menu, MenuButton, MenuItem, MenuItems } from "@headlessui/react";
import { CaretDownIcon } from "@phosphor-icons/react/CaretDown";

import { cx } from "@/cva.config";
import { btnVariants, iconVariants } from "@components/buttonVariants";
import LoadingSpinner from "@components/LoadingSpinner";
import { m } from "@localizations/messages.js";

export interface SplitButtonMenuItem {
  label: string;
  icon?: React.FC<{ className: string | undefined }>;
  onClick: () => void;
  active?: boolean;
  disabled?: boolean;
  // A second line under the label, such as why the item is disabled.
  description?: string;
}

type SplitButtonSize = "XS" | "SM";
type SplitButtonTheme = "light" | "primary";

const half = "group cursor-pointer outline-hidden";
const face = "relative inline-flex group-focus-visible:z-10 group-active:translate-y-0";
const caretPadding = { XS: "px-1", SM: "px-1.5" };

// eslint-disable-next-line react-refresh/only-export-components
export const SplitButtonPrimary = React.forwardRef<
  HTMLButtonElement,
  {
    icon?: React.FC<{ className: string | undefined }>;
    label: string;
    theme?: SplitButtonTheme;
    size?: SplitButtonSize;
    loading?: boolean;
  } & React.ButtonHTMLAttributes<HTMLButtonElement>
>(({ icon: Icon, label, theme = "light", size = "XS", loading, disabled, ...props }, ref) => (
  <button
    ref={ref}
    type="button"
    {...props}
    disabled={disabled || loading}
    aria-busy={loading || undefined}
    className={half}
  >
    <span className={cx(btnVariants({ size, theme }), face, "rounded-r-none")}>
      {loading && (
        <LoadingSpinner className={cx(iconVariants({ theme }), "absolute inset-0 m-auto size-4")} />
      )}
      <span className={cx("flex min-w-0 items-center gap-x-1.5", loading && "invisible")}>
        {Icon && <Icon className={cx(iconVariants({ size, theme }), "shrink-0")} />}
        <span className="truncate">{label}</span>
      </span>
    </span>
  </button>
));

SplitButtonPrimary.displayName = "SplitButtonPrimary";

export function SplitButtonGroup({ children }: { children: React.ReactNode }) {
  return <div className="inline-flex">{children}</div>;
}

export function SplitButtonCaret({
  menuItems,
  theme = "light",
  size = "XS",
  disabled,
  "data-testid": testId,
}: {
  menuItems: SplitButtonMenuItem[];
  theme?: SplitButtonTheme;
  size?: SplitButtonSize;
  disabled?: boolean;
  "data-testid"?: string;
}) {
  return (
    <Menu as="div" className="relative">
      <MenuButton
        disabled={disabled}
        data-testid={testId}
        aria-label={m.action_bar_more()}
        className={half}
      >
        <span
          className={cx(
            btnVariants({ size, theme }),
            face,
            "rounded-l-none",
            caretPadding[size],
            theme === "light" && "-ml-px",
          )}
        >
          <CaretDownIcon weight="bold" className={cx(iconVariants({ size, theme }), "size-3")} />
        </span>
      </MenuButton>

      <MenuItems
        anchor={{ to: "bottom end", gap: 4, padding: 8 }}
        transition
        className={cx(
          "z-20 max-w-xs min-w-[160px] origin-top-right rounded-xl bg-column p-1 shadow-panel outline-none",
          "data-[anchor^=top]:origin-bottom-right",
          "transition-[opacity,scale] duration-150 ease-[cubic-bezier(0.23,1,0.32,1)]",
          "data-closed:scale-[0.97] data-closed:opacity-0",
          "data-leave:duration-100 data-leave:ease-out data-leave:data-closed:scale-100",
          "motion-reduce:transition-none",
        )}
      >
        <div>
          {menuItems.map(item => (
            <MenuItem key={item.label}>
              <button
                type="button"
                className={cx(
                  "flex w-full cursor-pointer items-center gap-x-2 rounded-md px-2 py-1.5 text-xs font-medium text-ink",
                  "data-focus:bg-surface-strong/70",
                  item.active && "text-accent-ink",
                  item.disabled && "pointer-events-none text-ink-faint",
                )}
                disabled={item.disabled}
                onClick={item.onClick}
              >
                {item.icon && (
                  <item.icon
                    className={cx(
                      "h-3.5 shrink-0",
                      item.active ? "text-accent-ink" : "text-ink-subtle",
                    )}
                  />
                )}
                {item.description ? (
                  <span className="flex flex-col gap-y-0.5 text-left">
                    <span>{item.label}</span>
                    <span className="font-normal text-ink-subtle">{item.description}</span>
                  </span>
                ) : (
                  <span>{item.label}</span>
                )}
              </button>
            </MenuItem>
          ))}
        </div>
      </MenuItems>
    </Menu>
  );
}
