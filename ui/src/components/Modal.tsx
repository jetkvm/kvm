import React from "react";
import { Dialog, DialogBackdrop, DialogPanel } from "@headlessui/react";

import { cx } from "@/cva.config";

const Modal = React.memo(function Modal({
  children,
  open,
  onClose,
  placement = "top",
}: {
  children: React.ReactNode;
  open: boolean;
  onClose: () => void;
  placement?: "top" | "center" | "fill";
}) {
  return (
    <Dialog open={open} onClose={onClose} className="relative z-20">
      <DialogBackdrop
        transition
        className="fixed inset-0 bg-slate-950/35 transition-opacity data-closed:opacity-0 data-enter:duration-200 data-enter:ease-out data-leave:duration-150 data-leave:ease-in motion-reduce:transition-none dark:bg-black/60"
      />
      <div
        className={cx(
          "fixed inset-0 z-20 w-screen",
          placement === "fill" ? "overflow-hidden" : "overflow-y-auto",
        )}
        style={placement === "fill" ? undefined : { scrollbarGutter: "stable" }}
      >
        {/* TODO: This doesn't work well with other-sessions */}
        <div
          className={cx(
            "flex justify-center text-center",
            placement === "fill" && "h-dvh items-stretch md:items-center md:p-8",
            placement === "center" && "min-h-full items-end p-4 md:items-center",
            placement === "top" && "min-h-full items-end p-4 md:items-baseline",
          )}
        >
          <DialogPanel
            transition
            className={cx(
              "pointer-events-none relative w-full",
              placement === "top" && "md:my-8 md:mt-[10vh]!",
              "transition-[opacity,scale,translate] data-closed:opacity-0 data-enter:duration-200 data-enter:ease-[cubic-bezier(0.23,1,0.32,1)] data-leave:duration-150 data-leave:ease-in motion-reduce:transition-none max-md:data-closed:translate-y-3 md:data-closed:scale-[0.97]",
            )}
          >
            <div className="pointer-events-auto inline-block w-full text-left">
              <div className="flex justify-center" onClick={onClose}>
                <div className="pointer-events-none w-full" onClick={e => e.stopPropagation()}>
                  {children}
                </div>
              </div>
            </div>
          </DialogPanel>
        </div>
      </div>
    </Dialog>
  );
});

export default Modal;
