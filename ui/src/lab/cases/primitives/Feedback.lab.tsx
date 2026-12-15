import { Button } from "@components/Button";
import LoadingSpinner from "@components/LoadingSpinner";
import notifications from "@/notifications";

import { Case } from "../../Case";

export default function FeedbackLab() {
  return (
    <>
      <Case title="Spinners" className="flex items-center gap-6">
        <LoadingSpinner className="h-4 w-4 text-accent-ink" />
        <LoadingSpinner className="h-8 w-8 text-accent-ink" />
      </Case>

      <Case title="Notifications">
        <Button
          size="MD"
          theme="light"
          text="Show success"
          onClick={() => notifications.success("The settings are saved")}
        />
        <Button
          size="MD"
          theme="light"
          text="Show error"
          onClick={() => notifications.error("The device did not accept the settings")}
        />
      </Case>
    </>
  );
}
