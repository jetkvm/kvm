import { WarningIcon } from "@phosphor-icons/react/Warning";

import Card from "@components/Card";

interface FailsafeModeBannerProps {
  reason: string;
}

export function FailsafeModeBanner({ reason }: FailsafeModeBannerProps) {
  const getReasonMessage = () => {
    switch (reason) {
      case "native":
        return "Failsafe Mode Active: Native settings are currently unavailable";
      default:
        return "Failsafe Mode Active: Some settings may be unavailable";
    }
  };

  return (
    <Card>
      <div className="diagonal-stripes flex items-center gap-3 rounded p-4">
        <WarningIcon weight="fill" className="size-5 shrink-0 text-danger" />
        <p className="text-[13px] leading-5 font-medium text-ink">{getReasonMessage()}</p>
      </div>
    </Card>
  );
}
