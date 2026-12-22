import { CaretRightIcon } from "@phosphor-icons/react/CaretRight";
import { type ReactNode, useEffect, useId, useState } from "react";
import { Link } from "react-router";

import { cx } from "@/cva.config";
import { isOnDevice } from "@/main";
import { vpnAddress, type WireguardSettings, type WireguardStatus } from "@/utils/wireguard";
import { wireguardSummary } from "@/utils/wireguardStatus";
import { remoteAccessProviders } from "@components/RemoteAccessProviders";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import type { SettingsDestination } from "@components/SettingsSidebar";
import type { Tone } from "@components/StateLine";
import type { NetbirdStatus, TailscaleStatus, VncState } from "@hooks/stores";
import { useJsonRpc } from "@hooks/useJsonRpc";
import { useNetbirdStatus } from "@hooks/useNetbirdStatus";
import { useTailscaleStatus } from "@hooks/useTailscaleStatus";
import { useVncState } from "@hooks/useVncState";
import { m } from "@localizations/messages.js";
import type { CloudState } from "@routes/adopt";

// Cloud and WireGuard have no status events. Wait for each reply before polling again.
function useSnapshot<T>(send: ReturnType<typeof useJsonRpc>["send"], method: string) {
  const [value, setValue] = useState<T | null>();
  useEffect(() => {
    let cancelled = false;
    let timer: number | undefined;
    function read() {
      void send(method, {}, resp => {
        if (cancelled) return;
        setValue("error" in resp ? null : (resp.result as T));
        if (!("error" in resp && resp.error.code === -32601)) {
          timer = window.setTimeout(read, 5000);
        }
      });
    }
    read();
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [method, send]);
  return value;
}

type Connection = { summary: ReactNode; status?: string; tone?: Tone };

function cloudConnection(cloud: CloudState): Connection {
  if (!cloud.connected) return { summary: m.welcome_remote_cloud() };
  return {
    summary: cloud.appUrl?.replace(/^https?:\/\//, "") || m.welcome_remote_cloud_connected(),
    status:
      cloud.online === undefined
        ? m.remote_access_registered()
        : cloud.online
          ? m.peer_connection_connected()
          : m.peer_connection_disconnected(),
    tone: cloud.online ? "ok" : "idle",
  };
}

function stoppedConnection(summary: ReactNode, hasStoredState?: boolean): Connection {
  // Older firmware only reports that the client is off. Offer setup only
  // when the device confirms there is no saved state.
  return { summary, status: hasStoredState === false ? undefined : m.wireguard_status_off() };
}

function networkSummary(name?: string, ip?: string) {
  if (!name || !ip) return name || ip;
  return (
    <>
      <span className="max-sm:block max-sm:truncate" title={name}>
        {name}
      </span>
      <span className="hidden sm:inline"> · </span>
      {ip}
    </>
  );
}

function tailscaleConnection(ts: TailscaleStatus): Connection {
  const ip = ts.self?.tailscaleIPs?.find(ip => !ip.includes(":")) ?? ts.self?.tailscaleIPs?.[0];
  const summary = networkSummary(ts.tailnet, ip) || m.tailscale_description();
  if (ts.builtin && !ts.enabled) {
    return stoppedConnection(summary, ts.hasStoredState);
  }
  if (ts.backendState === "NeedsLogin")
    return { summary, status: m.tailscale_needs_login(), tone: "attention" };
  if (ts.backendState === "NeedsMachineAuth")
    return { summary, status: m.tailscale_needs_approval(), tone: "attention" };
  if (ts.running) return { summary, status: m.tailscale_connected(), tone: "ok" };
  if (ts.error || !ts.builtin)
    return { summary, status: m.tailscale_stopped(), tone: ts.error ? "error" : "idle" };
  return { summary, status: m.tailscale_connecting() };
}

function netbirdConnection(nb: NetbirdStatus): Connection {
  const summary = networkSummary(nb.dnsName, nb.ipv4 || nb.ipv6) || m.netbird_description();
  if (!nb.enabled) return stoppedConnection(summary, nb.hasStoredState);
  if (nb.state === "needs-login")
    return {
      summary,
      status: nb.loginURL ? m.netbird_waiting_confirmation() : m.netbird_needs_login(),
      tone: "attention",
    };
  if (nb.state === "connected") return { summary, status: m.netbird_connected(), tone: "ok" };
  return { summary, status: m.netbird_connecting(), tone: nb.error ? "error" : "busy" };
}

function wireguardConnection(settings: WireguardSettings, status: WireguardStatus): Connection {
  const { peers } = settings;
  if (!peers.length) return { summary: m.wireguard_description() };
  const summary =
    (peers.length === 1 && peers[0].endpoint) ||
    vpnAddress(settings.addresses) ||
    m.wireguard_description();
  const { label, tone } = wireguardSummary(settings, status);
  return { summary, status: label, tone };
}

function vncConnection(vnc: VncState): Connection {
  const summary = m.vnc_description();
  if (!vnc.enabled) {
    return vnc.vncPassword ? { summary, status: m.wireguard_status_off() } : { summary };
  }
  if (vnc.error) return { summary, status: m.vnc_status_failed(), tone: "error" };
  if (vnc.viewers.length > 0) return { summary, status: m.vnc_status_in_use(), tone: "ok" };
  return { summary, status: m.vnc_status_on(), tone: "ok" };
}

function ProviderRow({
  provider,
  connection,
}: {
  provider: SettingsDestination;
  connection: Connection;
}) {
  const Icon = provider.icon;
  const { summary, status, tone } = connection;
  const issue = tone === "attention" || tone === "error";
  const id = useId();
  return (
    <Link
      to={`../../${provider.to}`}
      aria-label={provider.label}
      aria-describedby={`${id}-status ${id}-summary`}
      className="group/row grid w-full grid-cols-[auto_minmax(0,1fr)_fit-content(40%)_auto] items-center gap-x-2 px-3 py-4 text-[13px] transition-colors duration-150 first:rounded-t-xl last:rounded-b-xl hover:bg-surface-hover focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent sm:gap-x-3 sm:px-4"
    >
      <span className="grid size-9 place-items-center rounded-lg bg-column text-accent-ink shadow-xs ring-1 ring-line dark:bg-surface-strong">
        <Icon className="size-5" />
      </span>
      <span className="min-w-0 wrap-anywhere">
        <span className="block text-sm font-medium">{provider.label}</span>
        <span id={`${id}-summary`} className="block text-[12.5px] text-ink-subtle">
          {summary}
        </span>
      </span>
      <span id={`${id}-status`} className="min-w-0 text-xs font-medium wrap-anywhere">
        {status ? (
          <span
            className={cx(
              "flex items-center gap-1.5",
              issue ? "text-amber-700 dark:text-amber-400" : "text-ink-muted",
            )}
          >
            <span
              className={cx(
                "size-1.5 shrink-0 rounded-full",
                tone === "ok" ? "bg-green-500" : issue ? "bg-amber-500" : "bg-ink-faint",
              )}
            />
            {status}
          </span>
        ) : (
          <span className="text-accent-ink">{m.remote_access_set_up()}</span>
        )}
      </span>
      <span className="text-ink-faint transition-colors duration-150 group-hover/row:text-accent-ink">
        <CaretRightIcon className="size-4" />
      </span>
    </Link>
  );
}

export default function SettingsAccessRemoteRoute() {
  const { send } = useJsonRpc();
  const cloud = useSnapshot<CloudState>(send, "getCloudState");
  const ts = useTailscaleStatus();
  const nb = useNetbirdStatus();
  const settings = useSnapshot<WireguardSettings>(send, "getWireguardSettings");
  const wg = useSnapshot<WireguardStatus>(send, "getWireguardStatus");
  const vnc = useVncState();
  const connections = {
    "access/cloud": cloud && cloudConnection(cloud),
    "access/tailscale": ts.status?.installed && tailscaleConnection(ts.status),
    "access/netbird": nb.status && netbirdConnection(nb.status),
    "access/wireguard": settings && wg && wireguardConnection(settings, wg),
    "access/vnc": vnc.state && vncConnection(vnc.state),
  };
  const loading =
    cloud === undefined ||
    (!ts.status && !ts.unavailable) ||
    (!nb.status && !nb.unavailable) ||
    settings === undefined ||
    wg === undefined ||
    (!vnc.state && !vnc.unavailable);
  const rows = remoteAccessProviders().flatMap(provider => {
    const connection = connections[provider.to];
    return connection ? [{ provider, connection }] : [];
  });
  const saved = rows.filter(row => row.connection.status);
  const available = rows.filter(row => !row.connection.status);
  return (
    <>
      <SettingsPageHeader
        title={m.remote_access_title()}
        description={m.remote_access_description()}
      />
      {saved.length > 0 && (
        <SettingsSection title={m.remote_access_connections()} className="*:py-4 md:*:py-4">
          {saved.map(row => (
            <ProviderRow key={row.provider.to} {...row} />
          ))}
        </SettingsSection>
      )}
      {available.length > 0 && (
        <SettingsSection title={m.remote_access_available()} className="*:py-4 md:*:py-4">
          {available.map(row => (
            <ProviderRow key={row.provider.to} {...row} />
          ))}
        </SettingsSection>
      )}
      {loading && <p role="status">{m.loading()}</p>}
      {!loading && rows.length === 0 && <p role="status">{m.remote_access_unavailable()}</p>}
      {isOnDevice && (
        <Link
          to=".."
          className="flex items-center gap-1 px-1 text-[13px] text-accent-ink hover:underline"
        >
          {m.settings_access()}
          <CaretRightIcon />
        </Link>
      )}
    </>
  );
}
