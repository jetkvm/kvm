import { CloseButton, DialogDescription, DialogTitle } from "@headlessui/react";
import { WarningIcon } from "@phosphor-icons/react/Warning";
import { WarningCircleIcon } from "@phosphor-icons/react/WarningCircle";

import { cx } from "@/cva.config";
import { Button } from "@components/Button";
import Modal from "@components/Modal";
import { m } from "@localizations/messages.js";

type Variant = "danger" | "success" | "warning" | "info";

interface ConfirmDialogPanelProps {
  title: string;
  description?: React.ReactNode;
  children?: React.ReactNode;
  variant?: Variant;
  wide?: boolean;
  confirmText?: string;
  cancelText?: string | null;
  onConfirm: () => void;
  isConfirming?: boolean;
  // Set when the panel is inside a Dialog, so the dialog is named and described by it.
  inDialog?: boolean;
}

interface ConfirmDialogProps extends ConfirmDialogPanelProps {
  open: boolean;
  onClose: () => void;
}

const variantConfig: Record<
  Variant,
  { icon?: React.ElementType; iconClass?: string; buttonTheme: "danger" | "primary" }
> = {
  danger: { icon: WarningCircleIcon, iconClass: "text-danger-ink", buttonTheme: "danger" },
  warning: {
    icon: WarningIcon,
    iconClass: "text-amber-600 dark:text-amber-400",
    buttonTheme: "primary",
  },
  success: { buttonTheme: "primary" },
  info: { buttonTheme: "primary" },
};

export function ConfirmDialogPanel({
  title,
  description,
  children,
  variant = "info",
  wide = false,
  confirmText = m.confirm(),
  cancelText = m.cancel(),
  onConfirm,
  isConfirming = false,
  inDialog = false,
}: ConfirmDialogPanelProps) {
  const { icon: Icon, iconClass, buttonTheme } = variantConfig[variant];
  const Title = inDialog ? DialogTitle : "h2";
  const Description = inDialog ? DialogDescription : "div";

  return (
    <form
      className={cx(
        "pointer-events-auto mx-auto w-full rounded-2xl bg-column p-5 text-left shadow-panel",
        wide ? "max-w-[460px]" : "max-w-[380px]",
      )}
      onSubmit={event => {
        event.preventDefault();
        event.stopPropagation();
        onConfirm();
      }}
    >
      <div className="flex items-center gap-2">
        {Icon && (
          <Icon aria-hidden weight="fill" className={cx("size-[18px] shrink-0", iconClass)} />
        )}
        <Title className="text-[15px] leading-6 font-semibold text-ink">{title}</Title>
      </div>
      {description && (
        <Description className="mt-1 space-y-2 text-[13px] leading-5 text-ink-muted">
          {description}
        </Description>
      )}
      {children && (
        <div className="mt-3 space-y-3 text-[13px] leading-5 text-ink-muted">{children}</div>
      )}

      <div className="mt-5 flex justify-end gap-2">
        {cancelText && <CloseButton as={Button} size="SM" theme="light" text={cancelText} />}
        <Button
          size="SM"
          type="submit"
          theme={buttonTheme}
          text={confirmText}
          loading={isConfirming}
        />
      </div>
    </form>
  );
}

type DialogListItem = string | { when: string; then: string };

export function DialogList({ title, items }: { title?: string; items: DialogListItem[] }) {
  return (
    <div>
      {title && <p className="mb-1.5 text-xs font-medium text-ink-subtle">{title}</p>}
      <ul className="divide-y divide-line well">
        {items.map(item =>
          typeof item === "string" ? (
            <li key={item} className="px-3 py-2 font-medium text-ink">
              {item}
            </li>
          ) : (
            <li key={item.when} className="px-3 py-2">
              <span className="block text-xs text-ink-subtle">{item.when}</span>
              <span className="block font-medium text-ink">{item.then}</span>
            </li>
          ),
        )}
      </ul>
    </div>
  );
}

export function ConfirmDialog({ open, onClose, ...panel }: ConfirmDialogProps) {
  const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.key === "Escape") {
      e.stopPropagation();
      onClose();
    }
  };

  return (
    <div onKeyDown={handleKeyDown}>
      <Modal open={open} onClose={onClose} placement="center">
        <ConfirmDialogPanel {...panel} inDialog />
      </Modal>
    </div>
  );
}
