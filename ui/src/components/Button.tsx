import React, { JSX } from "react";
import { Link, type LinkProps, useNavigation } from "react-router";

import { cx } from "@/cva.config";
import { btnVariants, iconVariants, type sizes, type themes } from "@components/buttonVariants";
import ExtLink from "@components/ExtLink";
import LoadingSpinner from "@components/LoadingSpinner";

interface ButtonContentPropsType {
  text?: string | React.ReactNode;
  LeadingIcon?: React.FC<{ className: string | undefined }> | null;
  TrailingIcon?: React.FC<{ className: string | undefined }> | null;
  fullWidth?: boolean;
  className?: string;
  textAlign?: "left" | "center";
  size: keyof typeof sizes;
  theme: keyof typeof themes;
  loading?: boolean;
}

function ButtonContent(props: ButtonContentPropsType) {
  const { text, LeadingIcon, TrailingIcon, fullWidth, className, textAlign, loading } = props;

  // Based on the size prop, we'll use the corresponding variant classnames
  const iconClassName = iconVariants(props);
  const btnClassName = btnVariants(props);
  return (
    <div className={cx(className, fullWidth ? "flex" : "inline-flex", "relative", btnClassName)}>
      {loading && (
        <LoadingSpinner
          className={cx(iconVariants({ theme: props.theme }), "absolute inset-0 m-auto size-4")}
        />
      )}
      <div
        className={cx(
          "flex w-full min-w-0 items-center gap-x-1.5 text-center",
          textAlign === "left" ? "text-left!" : "",
          textAlign === "center" ? "text-center!" : "",
          loading && "opacity-0",
        )}
      >
        {LeadingIcon && <LeadingIcon className={cx(iconClassName, "shrink-0 justify-start")} />}

        {text && typeof text === "string" ? (
          <span className="relative w-full truncate">{text}</span>
        ) : (
          text
        )}

        {TrailingIcon && <TrailingIcon className={cx(iconClassName, "shrink-0 justify-end")} />}
      </div>
    </div>
  );
}

export type ButtonPropsType = Pick<
  JSX.IntrinsicElements["button"],
  | "type"
  | "disabled"
  | "onClick"
  | "name"
  | "value"
  | "formNoValidate"
  | "onMouseLeave"
  | "onMouseDown"
  | "onMouseUp"
  | "aria-label"
  | "aria-description"
  | "aria-pressed"
  | "aria-expanded"
  | "aria-haspopup"
> &
  React.ComponentProps<typeof ButtonContent> & { "data-testid"?: string };

// eslint-disable-next-line react-refresh/only-export-components
export const Button = React.forwardRef<HTMLButtonElement, ButtonPropsType>(
  ({ type, disabled, onClick, formNoValidate, loading, ...props }, ref) => {
    const navigation = useNavigation();
    const busy =
      loading ??
      (type === "submit" &&
        (navigation.state === "submitting" || navigation.state === "loading") &&
        navigation.formMethod?.toLowerCase() === "post");
    const classes = cx(
      "group cursor-pointer outline-hidden",
      props.fullWidth ? "w-full" : "",
      busy ? "pointer-events-none" : "",
    );
    return (
      <button
        ref={ref}
        formNoValidate={formNoValidate}
        className={classes}
        type={type ?? "button"}
        disabled={disabled || busy}
        aria-busy={busy || undefined}
        onClick={onClick}
        onMouseDown={props?.onMouseDown}
        onMouseUp={props?.onMouseUp}
        onMouseLeave={props?.onMouseLeave}
        name={props.name}
        value={props.value}
        aria-label={props["aria-label"]}
        aria-description={props["aria-description"]}
        aria-pressed={props["aria-pressed"]}
        aria-expanded={props["aria-expanded"]}
        aria-haspopup={props["aria-haspopup"]}
        data-testid={props["data-testid"]}
      >
        <ButtonContent {...props} loading={busy} />
      </button>
    );
  },
);

Button.displayName = "Button";

type LinkPropsType = Pick<LinkProps, "to" | "target" | "reloadDocument" | "download"> &
  React.ComponentProps<typeof ButtonContent> & { disabled?: boolean; "aria-label"?: string };
export const LinkButton = ({ to, ...props }: LinkPropsType) => {
  const classes = cx(
    "group outline-hidden",
    props.disabled ? "pointer-events-none opacity-70!" : "",
    props.fullWidth ? "w-full" : "",
    props.loading ? "pointer-events-none" : "",
    props.className,
  );

  if (typeof to === "string" && to.startsWith("http")) {
    return (
      <ExtLink href={to} className={classes} target={props.target} aria-label={props["aria-label"]}>
        <ButtonContent {...props} />
      </ExtLink>
    );
  } else {
    return (
      <Link
        to={to}
        reloadDocument={props.reloadDocument}
        className={classes}
        aria-label={props["aria-label"]}
      >
        <ButtonContent {...props} />
      </Link>
    );
  }
};
