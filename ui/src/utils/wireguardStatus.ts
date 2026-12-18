import { formatters } from "@/utils";
import {
  peerState,
  peerTone,
  type PeerState,
  type WireguardStatus,
  type WireguardSettings,
} from "@/utils/wireguard";
import type { Tone } from "@components/StateLine";
import { m } from "@localizations/messages.js";

export function stateText(state: PeerState | undefined): { label: string; hint?: string } {
  switch (state?.kind) {
    case "connected":
      return { label: m.wireguard_status_connected() };
    case "connecting":
      return { label: m.wireguard_status_connecting() };
    case "no-answer":
      return { label: m.wireguard_peer_no_answer(), hint: m.wireguard_peer_no_answer_hint() };
    case "not-found":
      return {
        label: m.wireguard_peer_not_found(),
        hint: m.wireguard_peer_not_found_hint({ host: state.host }),
      };
    case "last-seen":
      return { label: m.wireguard_peer_last_seen({ time: ago(state.seconds) }) };
    case "waiting":
      return { label: m.wireguard_peer_not_connected() };
    default:
      return { label: m.wireguard_status_off() };
  }
}

export function ago(seconds: number) {
  return formatters.timeAgo(new Date(Date.now() - seconds * 1000)) ?? "";
}

export function wireguardPeers(settings: WireguardSettings | null, status: WireguardStatus | null) {
  const states = (settings?.peers ?? []).map(peer =>
    peerState(
      status?.peers?.find(p => p.publicKey === peer.public_key),
      Boolean(peer.endpoint),
    ),
  );
  const connected = states.filter(state => state?.kind === "connected").length;
  return { states, connected };
}

export function wireguardSummary(
  settings: WireguardSettings,
  status: WireguardStatus,
  { states, connected } = wireguardPeers(settings, status),
): { label: string; tone: Tone; hint?: string } {
  if (!settings.enabled) return { tone: "idle", label: m.wireguard_status_off() };
  if (status.error) return { tone: "error", label: m.wireguard_status_failed() };
  if (states.length === 1) return { tone: peerTone(states[0]), ...stateText(states[0]) };
  return {
    tone: connected > 0 ? "ok" : "idle",
    label: m.wireguard_status_some({ connected, total: settings.peers.length }),
  };
}
