import { Fragment } from "react";

import { NetworkState } from "@hooks/stores";
import { InfoRow } from "@components/InfoRow";
import { SettingsSection } from "@components/SettingsSection";
import { LifeTimeLabel } from "@routes/devices.$id.settings.network";
import { m } from "@localizations/messages.js";

function FlagLabel({ flag }: { flag: string }) {
  return (
    <span className="ml-2 rounded-full bg-red-600/10 px-2 py-1 text-[11px] leading-none font-medium text-red-700 dark:bg-red-400/15 dark:text-red-300">
      {flag}
    </span>
  );
}

export default function Ipv6NetworkCard({
  networkState,
}: {
  networkState: NetworkState | undefined;
}) {
  return (
    <SettingsSection title={m.ipv6_information()}>
      <InfoRow label={m.ipv6_link_local()}>{networkState?.ipv6_link_local}</InfoRow>
      {networkState?.ipv6_gateway && (
        <InfoRow label={m.ipv6_gateway()}>{networkState.ipv6_gateway}</InfoRow>
      )}
      {networkState?.ipv6_addresses?.map(addr => (
        <Fragment key={addr.address}>
          <InfoRow label={m.ipv6_address_label()}>
            {addr.address}
            {addr.flag_deprecated && <FlagLabel flag={m.network_ipv6_flag_deprecated()} />}
            {addr.flag_dad_failed && <FlagLabel flag={m.network_ipv6_flag_dad_failed()} />}
          </InfoRow>
          {addr.valid_lifetime && (
            <InfoRow label={m.ipv6_valid_lifetime()}>
              <LifeTimeLabel lifetime={addr.valid_lifetime} />
            </InfoRow>
          )}
          {addr.preferred_lifetime && (
            <InfoRow label={m.ipv6_preferred_lifetime()}>
              <LifeTimeLabel lifetime={addr.preferred_lifetime} />
            </InfoRow>
          )}
        </Fragment>
      ))}
    </SettingsSection>
  );
}
