import { useNavigate, useOutletContext } from "react-router";

import { ConfirmDialogPanel } from "@components/ConfirmDialog";
import { m } from "@localizations/messages";

interface ContextType {
  setupPeerConnection: () => Promise<void>;
}
/* TODO: Migrate to using URLs instead of the global state. To simplify the refactoring, we'll keep the global state for now. */

export default function OtherSessionRoute() {
  const outletContext = useOutletContext<ContextType>();
  const navigate = useNavigate();

  // Function to handle closing the modal
  const handleClose = () => {
    // Replace the entry, so Back cannot return to this page and retire the
    // session the user just took back.
    outletContext?.setupPeerConnection().then(() => navigate("..", { replace: true }));
  };

  return (
    <ConfirmDialogPanel
      title={m.other_session_detected()}
      description={m.other_session_take_over()}
      confirmText={m.other_session_use_here_button()}
      cancelText={null}
      onConfirm={handleClose}
    />
  );
}
