import { useState } from "react";
import { DialogTitle } from "@headlessui/react";

import { Button } from "@components/Button";
import Card from "@components/Card";
import { ConfirmDialog } from "@components/ConfirmDialog";
import Modal from "@components/Modal";

import { Case } from "../../Case";

const variants = ["danger", "success", "warning", "info"] as const;

export default function DialogLab() {
  const [open, setOpen] = useState<string | null>(null);
  const close = () => setOpen(null);

  return (
    <>
      <Case title="Confirm dialog">
        {variants.map(variant => (
          <Button
            key={variant}
            size="MD"
            theme="light"
            text={`Open ${variant}`}
            onClick={() => setOpen(variant)}
          />
        ))}
        <Button size="MD" theme="light" text="Open confirming" onClick={() => setOpen("busy")} />
        {variants.map(variant => (
          <ConfirmDialog
            key={variant}
            open={open === variant}
            onClose={close}
            onConfirm={close}
            variant={variant}
            title="Reboot the device?"
            description="The session ends and starts again when the device is back."
            confirmText="Reboot"
          />
        ))}
        <ConfirmDialog
          open={open === "busy"}
          onClose={close}
          onConfirm={close}
          variant="danger"
          title="Reset the configuration?"
          description="The device goes back to its default settings."
          confirmText="Reset"
          isConfirming
        />
      </Case>

      <Case title="Modal">
        <Button size="MD" theme="light" text="Open modal" onClick={() => setOpen("modal")} />
        <Modal open={open === "modal"} onClose={close}>
          <Card className="pointer-events-auto mx-auto max-w-md">
            <div className="space-y-4 p-6 text-left">
              <DialogTitle className="text-lg font-semibold text-black dark:text-white">
                Modal
              </DialogTitle>
              <p className="text-sm text-slate-700 dark:text-slate-300">
                The modal gives the backdrop and the position. The content is free.
              </p>
              <Button size="SM" theme="primary" text="Close" onClick={close} />
            </div>
          </Card>
        </Modal>
      </Case>
    </>
  );
}
