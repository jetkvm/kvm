import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import AgentAccessSettings, {
  AgentAddress,
  AgentClientId,
  AgentRole,
  AgentToken,
} from "@components/AgentAccessSettings";
import type { TailscaleCertState } from "@components/TailscaleHttps";
import { mDNSMode } from "@hooks/stores";
import { isOnDevice } from "@/main";
import notifications from "@/notifications";
import { callJsonRpc } from "@/utils/jsonrpc";

interface ApiAccessState {
  enabled: boolean;
  tokens: {
    id: string;
    name: string;
    role: AgentRole;
    client: AgentClientId;
    lastUsedAt: string | null;
    expiresAt: string | null;
  }[];
}

interface TailscaleStatus {
  running: boolean;
  self?: { dnsName: string; tailscaleIPs: string[] | null };
}

interface TLSState {
  mode: string;
  tailscale?: TailscaleCertState;
}

const refreshMs = 3000;

async function rpc<T>(method: string, params?: Record<string, unknown>): Promise<T> {
  const response = await callJsonRpc<T>({ method, params });
  if (response.error) {
    const detail = response.error.data;
    throw new Error(typeof detail === "string" && detail ? detail : response.error.message);
  }
  return response.result;
}

const date = (value: string | null) => (value ? new Date(value) : null);

export default function AgentAccessSection() {
  const [access, setAccess] = useState<ApiAccessState | null>(null);
  const [mdns, setMdns] = useState<mDNSMode>("unknown");
  const [tailscale, setTailscale] = useState<TailscaleStatus | null>(null);
  const [tls, setTls] = useState<TLSState | null>(null);
  const [network, setNetwork] = useState<{
    hostname?: string;
    ipv4_address?: string;
    ipv6_address?: string;
  }>({});
  const hostname = network.hostname;
  const ipv4 = network.ipv4_address;
  const ipv6 = network.ipv6_address;

  const lastRequest = useRef(0);
  const refresh = useCallback(async () => {
    const request = ++lastRequest.current;
    try {
      const next = await rpc<ApiAccessState>("getApiAccess");
      if (request === lastRequest.current) setAccess(next);
    } catch (error) {
      console.warn("Failed to read the API access state", error);
    }
  }, []);

  const change = useCallback(
    async (method: string, params: Record<string, unknown>) => {
      try {
        await rpc(method, params);
      } catch (error) {
        notifications.error(error instanceof Error ? error.message : String(error));
      }
      await refresh();
    },
    [refresh],
  );

  useEffect(() => {
    let lastTlsRead = 0;
    const readTls = async () => {
      const read = ++lastTlsRead;
      try {
        const next = await rpc<TLSState>("getTLSState");
        if (read === lastTlsRead) setTls(next);
      } catch (error) {
        console.warn("Failed to read the TLS state", error);
      }
    };
    void refresh();
    const timer = setInterval(() => {
      void refresh();
      void readTls();
    }, refreshMs);
    rpc<{ mdns_mode: mDNSMode }>("getNetworkSettings")
      .then(settings => setMdns(settings.mdns_mode))
      .catch(() => setMdns("unknown"));
    rpc<{ hostname?: string; ipv4_address?: string; ipv6_address?: string }>("getNetworkState")
      .then(setNetwork)
      .catch(() => setNetwork({}));
    rpc<TailscaleStatus>("getTailscaleStatus")
      .then(setTailscale)
      .catch(() => setTailscale(null));
    void readTls();
    return () => clearInterval(timer);
  }, [refresh]);

  const trustedName =
    tls?.mode === "tailscale" && tls.tailscale?.state === "on" ? tls.tailscale.domain : undefined;
  const browserAddress = `${
    window.location.hostname === trustedName ? "https" : "http"
  }://${window.location.hostname}`;

  const addresses = useMemo(() => {
    const list: AgentAddress[] = [];
    if (hostname && mdns !== "disabled" && mdns !== "unknown") {
      list.push({ network: "local", url: `http://${hostname}.local` });
    }
    if (ipv4) {
      list.push({ network: "local", url: `http://${ipv4.split("/")[0]}` });
    } else if (ipv6) {
      list.push({ network: "local", url: `http://[${ipv6.split("/")[0]}]` });
    }
    if (tailscale?.running && tailscale.self) {
      const host =
        tailscale.self.dnsName.replace(/\.$/, "") || tailscale.self.tailscaleIPs?.[0] || "";
      if (host) {
        const scheme = host === trustedName ? "https" : "http";
        list.push({ network: "tailscale", url: `${scheme}://${host}` });
      }
    }
    if (isOnDevice && !list.some(address => address.url === browserAddress)) {
      list.unshift({ network: "local", url: browserAddress });
    }
    return list;
  }, [browserAddress, hostname, ipv4, ipv6, mdns, tailscale, trustedName]);

  const defaultAddress = useMemo(() => {
    if (isOnDevice) return browserAddress;
    return (
      addresses.find(address => address.network === "tailscale")?.url ??
      addresses.find(address => /^http:\/\/[\d.]+$/.test(address.url))?.url ??
      addresses[0]?.url ??
      ""
    );
  }, [addresses, browserAddress]);

  const tokens = useMemo<AgentToken[]>(
    () =>
      (access?.tokens ?? []).map(token => ({
        id: token.id,
        name: token.name,
        role: token.role,
        client: token.client,
        lastUsedAt: date(token.lastUsedAt),
        expiresAt: date(token.expiresAt),
      })),
    [access],
  );

  if (!access || addresses.length === 0) return null;

  return (
    <AgentAccessSettings
      enabled={access.enabled}
      tokens={tokens}
      addresses={addresses}
      defaultAddress={defaultAddress}
      hostname={hostname}
      throughCloud={!isOnDevice}
      onEnabledChange={enabled => void change("setApiAccessEnabled", { enabled })}
      onCreate={async (name, role, client, expiresInDays) => {
        try {
          const created = await rpc<{ id: string; token: string }>("createApiToken", {
            name,
            role,
            client,
            expiresInDays: expiresInDays ?? 0,
          });
          await refresh();
          return { id: created.id, secret: created.token };
        } catch (error) {
          notifications.error(error instanceof Error ? error.message : String(error));
          return null;
        }
      }}
      onRevoke={id => void change("revokeApiToken", { id })}
    />
  );
}
