import { ArrowsCounterClockwiseIcon } from "@phosphor-icons/react/ArrowsCounterClockwise";
import { useCallback, useEffect, useState } from "react";

import { SettingsSection } from "@components/SettingsSection";
import { PublicIP } from "@hooks/stores";
import { m } from "@localizations/messages.js";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import notifications from "@/notifications";
import { formatters } from "@/utils";

const TimeAgoLabel = ({ date }: { date: Date }) => {
  const [timeAgo, setTimeAgo] = useState<string | undefined>(formatters.timeAgo(date));
  useEffect(() => {
    const interval = setInterval(() => {
      setTimeAgo(formatters.timeAgo(date));
    }, 1000);
    return () => clearInterval(interval);
  }, [date]);

  return <span className="shrink-0 text-sm text-ink-muted select-none">{timeAgo}</span>;
};

export default function PublicIPCard() {
  const { send } = useJsonRpc();

  const [publicIPs, setPublicIPs] = useState<PublicIP[]>([]);
  const refreshPublicIPs = useCallback(() => {
    send("getPublicIPAddresses", { refresh: true }, (resp: JsonRpcResponse) => {
      setPublicIPs([]);
      if ("error" in resp) {
        notifications.error(
          m.public_ip_card_refresh_error({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      const publicIPs = resp.result as PublicIP[];
      // sort the public IPs by IP address
      // IPv6 addresses are sorted after IPv4 addresses
      setPublicIPs(
        publicIPs.sort(({ ip: aIp }, { ip: bIp }) => {
          const aIsIPv6 = aIp.includes(":");
          const bIsIPv6 = bIp.includes(":");
          if (aIsIPv6 && !bIsIPv6) return 1;
          if (!aIsIPv6 && bIsIPv6) return -1;
          return aIp.localeCompare(bIp);
        }),
      );
    });
  }, [send, setPublicIPs]);

  useEffect(() => {
    refreshPublicIPs();
  }, [refreshPublicIPs]);

  return (
    <SettingsSection
      title={m.public_ip_card_header()}
      action={{
        text: m.public_ip_card_refresh(),
        LeadingIcon: ArrowsCounterClockwiseIcon,
        onClick: refreshPublicIPs,
      }}
    >
      {publicIPs.length === 0 ? (
        <div className="animate-pulse space-y-2">
          <div className="h-4 w-1/4 rounded bg-surface-strong" />
          <div className="h-4 w-1/3 rounded bg-surface-strong" />
        </div>
      ) : (
        publicIPs.map(ip => (
          <div key={ip.ip} className="flex justify-between gap-x-6">
            <span className="text-sm leading-5 font-medium break-all text-ink">{ip.ip}</span>
            {ip.last_updated && <TimeAgoLabel date={new Date(ip.last_updated)} />}
          </div>
        ))
      )}
    </SettingsSection>
  );
}
