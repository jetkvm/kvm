import { cx } from "@/cva.config";
import { NetworkState } from "@hooks/stores";
import { GridCard } from "@components/Card";
import { InfoRow } from "@components/InfoRow";
import { LifeTimeLabel } from "@routes/devices.$id.settings.network";
import { m } from "@localizations/messages.js";

export function FlagLabel({ flag, className }: { flag: string; className?: string }) {
  const classes = cx(
    "ml-2 rounded-sm bg-red-500 px-2 py-1 text-[10px] leading-none font-medium text-white dark:border",
    "bg-red-500 text-white dark:border-red-700 dark:bg-red-800 dark:text-red-50",
    className,
  );

  return <span className={classes}>{flag}</span>;
}

export default function Ipv6NetworkCard({
  networkState,
}: {
  networkState: NetworkState | undefined;
}) {
  return (
    <GridCard>
      <div className="animate-fadeIn p-4 text-black opacity-0 animation-duration-500 dark:text-white">
        <div className="space-y-3">
          <h3 className="text-base font-bold text-slate-900 dark:text-white">
            {m.ipv6_information()}
          </h3>

          <div className="space-y-2">
            <InfoRow label={m.ipv6_link_local()}>{networkState?.ipv6_link_local}</InfoRow>
            {networkState?.ipv6_gateway && (
              <InfoRow label={m.ipv6_gateway()}>{networkState.ipv6_gateway}</InfoRow>
            )}
          </div>

          {networkState?.ipv6_addresses && networkState.ipv6_addresses.length > 0 && (
            <div className="space-y-2 pt-2">
              <h4 className="text-sm font-semibold">{m.network_ipv6_addresses_header()}</h4>
              {networkState.ipv6_addresses.map(addr => (
                <div key={addr.address} className="space-y-2">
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
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </GridCard>
  );
}
