import { ShieldNetworkIcon as WireguardOpenIcon } from "@solar-icons/react/bold/shield-network";
import { ShieldNetworkIcon as WireguardIcon } from "@solar-icons/react/linear/shield-network";

import { cx } from "@/cva.config";
import { JetKVMMarkIcon, NetbirdIcon, TailscaleIcon } from "@components/Icons";
import { m } from "@localizations/messages.js";

function TailscaleGlyph({ className }: { className?: string }) {
  return <TailscaleIcon className={cx(className, "fill-current!")} />;
}

export function remoteAccessProviders() {
  return [
    { to: "access/cloud", label: m.access_provider_jetkvm(), icon: JetKVMMarkIcon },
    { to: "access/tailscale", label: m.tailscale_title(), icon: TailscaleGlyph },
    { to: "access/netbird", label: m.netbird_title(), icon: NetbirdIcon },
    {
      to: "access/wireguard",
      label: m.wireguard_title(),
      icon: WireguardIcon,
      openIcon: WireguardOpenIcon,
    },
  ] as const;
}
