import { ArrowsCounterClockwiseIcon } from "@phosphor-icons/react/ArrowsCounterClockwise";

import EmptyCard from "@components/EmptyCard";
import { InfoRow } from "@components/InfoRow";
import { SettingsSection } from "@components/SettingsSection";
import { LifeTimeLabel } from "@routes/devices.$id.settings.network";
import { NetworkState } from "@hooks/stores";
import { m } from "@localizations/messages.js";

function Lines({ values }: { values: string[] }) {
  return (
    <>
      {values.map(value => (
        <div key={value}>{value}</div>
      ))}
    </>
  );
}

export default function DhcpLeaseCard({
  networkState,
  setShowRenewLeaseConfirm,
}: {
  networkState: NetworkState | null;
  setShowRenewLeaseConfirm: (show: boolean) => void;
}) {
  const lease = networkState?.dhcp_lease;

  if (!lease || Object.keys(lease).length === 0) {
    return (
      <EmptyCard
        headline={m.dhcp_empty_lease_headline()}
        description={m.dhcp_empty_lease_description()}
      />
    );
  }

  return (
    <SettingsSection
      title={m.dhcp_lease_header()}
      action={{
        text: m.dhcp_lease_renew(),
        LeadingIcon: ArrowsCounterClockwiseIcon,
        onClick: () => setShowRenewLeaseConfirm(true),
      }}
    >
      {lease.ip && <InfoRow label={m.ip_address()}>{lease.ip}</InfoRow>}
      {lease.netmask && <InfoRow label={m.subnet_mask()}>{lease.netmask}</InfoRow>}
      {lease.routers && lease.routers.length > 0 && (
        <InfoRow label={m.dhcp_lease_gateway()}>
          <Lines values={lease.routers} />
        </InfoRow>
      )}
      {lease.dns_servers && (
        <InfoRow label={m.dns_servers()}>
          <Lines values={lease.dns_servers} />
        </InfoRow>
      )}
      {lease.server_id && <InfoRow label={m.dhcp_server()}>{lease.server_id}</InfoRow>}
      {lease.lease_expiry && (
        <InfoRow label={m.dhcp_lease_lease_expires()}>
          <LifeTimeLabel lifetime={`${lease.lease_expiry}`} />
        </InfoRow>
      )}
      {lease.domain && <InfoRow label={m.dhcp_lease_domain()}>{lease.domain}</InfoRow>}
      {lease.hostname && <InfoRow label={m.dhcp_lease_hostname()}>{lease.hostname}</InfoRow>}
      {lease.ntp_servers && lease.ntp_servers.length > 0 && (
        <InfoRow label={m.ntp_servers()}>
          <Lines values={lease.ntp_servers} />
        </InfoRow>
      )}
      {lease.broadcast && <InfoRow label={m.dhcp_lease_broadcast()}>{lease.broadcast}</InfoRow>}
      {lease.mtu && <InfoRow label={m.dhcp_lease_maximum_transfer_unit()}>{lease.mtu}</InfoRow>}
      {lease.ttl && <InfoRow label={m.dhcp_lease_time_to_live()}>{lease.ttl}</InfoRow>}
      {lease.bootp_next_server && (
        <InfoRow label={m.dhcp_lease_boot_next_server()}>{lease.bootp_next_server}</InfoRow>
      )}
      {lease.bootp_server_name && (
        <InfoRow label={m.dhcp_lease_boot_server_name()}>{lease.bootp_server_name}</InfoRow>
      )}
      {lease.bootp_file && <InfoRow label={m.dhcp_lease_boot_file()}>{lease.bootp_file}</InfoRow>}
      {lease.dhcp_client && (
        <InfoRow label={m.network_dhcp_client_title()}>{lease.dhcp_client}</InfoRow>
      )}
    </SettingsSection>
  );
}
