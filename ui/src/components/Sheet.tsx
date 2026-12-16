import { type ReactNode, useRef } from "react";
import { Drawer } from "vaul";

export function Sheet({
  open,
  onClose,
  label,
  children,
}: {
  open: boolean;
  onClose: () => void;
  label: string;
  children: ReactNode;
}) {
  const opener = useRef<HTMLElement | null>(null);

  return (
    <Drawer.Root open={open} onOpenChange={next => !next && onClose()} autoFocus>
      <Drawer.Portal>
        <Drawer.Overlay className="fixed inset-0 z-20 bg-slate-950/35 dark:bg-black/60" />
        <Drawer.Content
          aria-describedby={undefined}
          onOpenAutoFocus={() => {
            // The action bar opens this sheet without a Drawer.Trigger.
            const active = document.activeElement;
            opener.current = active instanceof HTMLElement ? active : null;
          }}
          onCloseAutoFocus={event => {
            event.preventDefault();
            opener.current?.focus({ preventScroll: true });
            opener.current = null;
          }}
          onKeyDown={event => event.stopPropagation()}
          onKeyUp={event => event.stopPropagation()}
          onPaste={event => event.stopPropagation()}
          className="fixed inset-x-0 bottom-0 z-20 flex h-[86dvh] flex-col overflow-hidden rounded-t-2xl bg-column pb-[env(safe-area-inset-bottom)] shadow-panel outline-none"
        >
          <Drawer.Title className="sr-only">{label}</Drawer.Title>
          <div aria-hidden className="mx-auto mt-2 h-1 w-9 shrink-0 rounded-full bg-line-strong" />
          {children}
        </Drawer.Content>
      </Drawer.Portal>
    </Drawer.Root>
  );
}
