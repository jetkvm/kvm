export interface WireguardPeer {
  name?: string;
  public_key: string;
  preshared_key?: string;
  endpoint?: string;
  allowed_ips: string[];
  persistent_keepalive: number;
}

export interface WireguardSettings {
  enabled: boolean;
  private_key?: string;
  addresses: string[];
  listen_port?: number;
  mtu?: number;
  peers: WireguardPeer[];
}

export interface WireguardPeerStatus {
  name?: string;
  publicKey: string;
  endpoint?: string;
  secondsSinceHandshake?: number;
  rxBytes: number;
  txBytes: number;
  unresolvedHost?: string;
  unanswered?: boolean;
}

export interface WireguardStatus {
  enabled: boolean;
  up: boolean;
  publicKey?: string;
  listenPort?: number;
  error?: string;
  peers: WireguardPeerStatus[];
}

export const RECENT_HANDSHAKE_SEC = 180;
export function configText(settings: WireguardSettings): string {
  const lines = ["[Interface]"];
  if (settings.private_key) lines.push(`PrivateKey = ${settings.private_key}`);
  if (settings.addresses.length) lines.push(`Address = ${settings.addresses.join(", ")}`);
  if (settings.listen_port) lines.push(`ListenPort = ${settings.listen_port}`);
  if (settings.mtu) lines.push(`MTU = ${settings.mtu}`);
  for (const peer of settings.peers) {
    lines.push("", "[Peer]", `PublicKey = ${peer.public_key}`);
    if (peer.preshared_key) lines.push(`PresharedKey = ${peer.preshared_key}`);
    if (peer.endpoint) lines.push(`Endpoint = ${peer.endpoint}`);
    if (peer.allowed_ips.length) lines.push(`AllowedIPs = ${peer.allowed_ips.join(", ")}`);
    if (peer.persistent_keepalive) {
      lines.push(`PersistentKeepalive = ${peer.persistent_keepalive}`);
    }
  }
  return lines.join("\n") + "\n";
}

export function fromConfig(
  parsed: WireguardSettings,
  current: WireguardSettings,
): WireguardSettings {
  const names = new Map(current.peers.map(peer => [peer.public_key, peer.name]));
  return {
    enabled: current.peers.length > 0 ? current.enabled : true,
    private_key: parsed.private_key || current.private_key || "",
    addresses: parsed.addresses ?? [],
    listen_port: parsed.listen_port ?? 0,
    mtu: parsed.mtu ?? 0,
    peers: (parsed.peers ?? []).map(peer => ({
      ...peer,
      name: names.get(peer.public_key) ?? "",
    })),
  };
}

export function plainError(error: string, peers: number): string {
  const text = peers === 1 ? error.replace(/^peer 1: /i, "") : error;
  return text.charAt(0).toUpperCase() + text.slice(1);
}

export function vpnAddress(addresses: string[]): string | undefined {
  const bare = addresses.map(address => address.split("/")[0]);
  return bare.find(address => !address.includes(":")) ?? bare[0];
}

export function peerTitle(peer: {
  name?: string;
  endpoint?: string;
  allowed_ips?: string[];
}): string | undefined {
  return (
    peer.name ||
    peer.endpoint?.replace(/:\d+$/, "").replace(/^\[(.*)\]$/, "$1") ||
    peer.allowed_ips?.[0]
  );
}

export type PeerState =
  | { kind: "connected" }
  | { kind: "connecting" }
  | { kind: "waiting" }
  | { kind: "no-answer" }
  | { kind: "not-found"; host: string }
  | { kind: "last-seen"; seconds: number };

export function peerState(
  status: WireguardPeerStatus | undefined,
  dials: boolean,
): PeerState | undefined {
  if (!status) return undefined;
  if (status.unresolvedHost) return { kind: "not-found", host: status.unresolvedHost };
  const seconds = status.secondsSinceHandshake;
  if (seconds !== undefined && seconds < RECENT_HANDSHAKE_SEC) return { kind: "connected" };
  if (status.unanswered) return { kind: "no-answer" };
  if (seconds !== undefined) return { kind: "last-seen", seconds };
  return dials ? { kind: "connecting" } : { kind: "waiting" };
}

export type Tone = "ok" | "attention" | "error" | "idle" | "busy";

export function peerTone(state: PeerState | undefined): Tone {
  switch (state?.kind) {
    case "connected":
      return "ok";
    case "no-answer":
    case "not-found":
      return "attention";
    case "connecting":
      return "busy";
    default:
      return "idle";
  }
}
