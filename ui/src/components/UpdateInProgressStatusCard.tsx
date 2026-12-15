import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { Button } from "@components/Button";
import { StatusCard } from "@components/StatusCard";
import { m } from "@localizations/messages.js";

export default function UpdateInProgressStatusCard() {
  const { navigateTo } = useDeviceUiNavigation();

  return (
    <StatusCard
      state="busy"
      title={m.update_in_progress()}
      description={m.updating_leave_device_on()}
    >
      <Button
        size="SM"
        theme="light"
        text={m.view_details()}
        onClick={() => navigateTo("/settings/general/update")}
      />
    </StatusCard>
  );
}
