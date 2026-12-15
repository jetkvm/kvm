import { useEffect } from "react";
import { AnimatePresence, motion } from "framer-motion";

import { formatters } from "@/utils";
import { m } from "@localizations/messages.js";
import { Button } from "@components/Button";
import { StatusCard } from "@components/StatusCard";
import { useGuestFileTransferStore } from "@hooks/useGuestFileDrop";

// How long a completed transfer stays on screen before it clears itself.
const doneVisibleMs = 2000;

// Progress of the files being sent to the remote host after a drop on the
// video, in the same status card the firmware update uses.
export default function GuestFileTransferStatusCard() {
  const { visible, transfers, cancel, hide } = useGuestFileTransferStore();
  const sending = cancel !== null;
  const failed = transfers.some(
    transfer => transfer.status === "failed" || transfer.status === "cancelled",
  );
  const sent = transfers.reduce((total, transfer) => total + transfer.sent, 0);
  const size = transfers.reduce((total, transfer) => total + transfer.size, 0);
  const percent = size === 0 ? 100 : Math.min(100, Math.round((sent / size) * 100));
  const subject =
    transfers.length === 1
      ? transfers[0].name
      : m.guest_file_transfer_count({ count: transfers.length });

  // A finished transfer clears itself; one that failed stays until it is
  // dismissed, so the reason does not disappear before it is read.
  useEffect(() => {
    if (!visible || sending || failed) return;
    const timer = window.setTimeout(hide, doneVisibleMs);
    return () => window.clearTimeout(timer);
  }, [visible, sending, failed, hide]);

  return (
    <AnimatePresence>
      {visible && (
        <motion.div
          className="pointer-events-none fixed inset-0 top-16 z-10 mx-auto flex h-full w-full max-w-xl translate-y-8 items-start justify-center"
          initial={{ opacity: 0, y: -20 }}
          animate={{ opacity: 1, y: 0 }}
          exit={{ opacity: 0, y: -20 }}
          transition={{ duration: 0.3, ease: "easeInOut" }}
        >
          <StatusCard
            state={sending ? "busy" : failed ? "failed" : "done"}
            title={sending ? m.guest_file_transfer_title() : m.guest_file_transfer_done()}
            description={
              <span className="block truncate">
                {sending
                  ? `${subject} — ${formatters.bytes(sent)} / ${formatters.bytes(size)}`
                  : failed
                    ? m.guest_file_status_failed()
                    : m.guest_file_transfer_destination()}
              </span>
            }
            progress={sending ? percent : 100}
          >
            <Button
              size="SM"
              theme="light"
              text={sending ? m.cancel() : m.close()}
              onClick={() => (sending ? cancel?.() : hide())}
              data-testid="guest-file-transfer-dismiss"
            />
          </StatusCard>
        </motion.div>
      )}
    </AnimatePresence>
  );
}
