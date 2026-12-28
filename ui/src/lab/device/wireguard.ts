import type { DeviceState } from "./state";

type Params = Record<string, unknown>;

interface Peer {
  name?: string;
  public_key: string;
  preshared_key?: string;
  endpoint?: string;
  allowed_ips: string[];
  persistent_keepalive: number;
}

interface Settings {
  enabled: boolean;
  private_key?: string;
  addresses: string[];
  listen_port?: number;
  mtu?: number;
  peers: Peer[];
}

const MASK = "********";
const KEY = /^[A-Za-z0-9+/]{43}=$/;
const HANDSHAKE_MS = 1500;
const GRACE_MS = 4000;

const refuse = (data: string): never => {
  const error = { code: -32603, message: "Internal error", data };
  throw error;
};

const newKey = () => btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))));

const list = (value: string) => value.split(/[\s,]+/).filter(Boolean);

function parse(text: string): Settings {
  const settings: Settings = { enabled: false, addresses: [], peers: [] };
  let section = "";
  let sawInterface = false;
  let peer: Peer | null = null;
  text.split("\n").forEach((raw, index) => {
    const line = raw.split("#")[0].trim();
    if (!line) return;
    if (line.startsWith("[") && line.endsWith("]")) {
      section = line.slice(1, -1).trim().toLowerCase();
      if (section === "interface") sawInterface = true;
      else if (section === "peer") {
        peer = { public_key: "", allowed_ips: [], persistent_keepalive: 0 };
        settings.peers.push(peer);
      } else refuse(`line ${index + 1}: unknown section [${section}]`);
      return;
    }
    const cut = line.indexOf("=");
    if (cut < 0) refuse(`line ${index + 1}: expected key = value`);
    const key = line.slice(0, cut).trim().toLowerCase();
    const value = line.slice(cut + 1).trim();
    if (section === "interface") {
      if (key === "privatekey") settings.private_key = value;
      if (key === "address") settings.addresses.push(...list(value));
      if (key === "listenport") settings.listen_port = Number(value);
      if (key === "mtu") settings.mtu = Number(value);
    } else if (section === "peer" && peer) {
      if (key === "publickey") peer.public_key = value;
      if (key === "presharedkey") peer.preshared_key = value;
      if (key === "endpoint") peer.endpoint = value;
      if (key === "allowedips") peer.allowed_ips.push(...list(value));
      if (key === "persistentkeepalive") peer.persistent_keepalive = Number(value) || 0;
    } else refuse(`line ${index + 1}: option outside of an [Interface] or [Peer] section`);
  });
  if (!sawInterface && settings.peers.length === 0) {
    refuse("no [Interface] or [Peer] section found");
  }
  for (const each of settings.peers) {
    if (each.endpoint && !each.persistent_keepalive) each.persistent_keepalive = 25;
  }
  return settings;
}

function validate(settings: Settings) {
  if (settings.private_key && settings.private_key !== MASK && !KEY.test(settings.private_key)) {
    refuse("private key is not a valid WireGuard key");
  }
  for (const address of settings.addresses) {
    if (!/^[0-9a-fA-F:.]+(\/\d{1,3})?$/.test(address)) {
      refuse(`address "${address}" is not a valid IP address`);
    }
  }
  if (settings.listen_port && (settings.listen_port < 1 || settings.listen_port > 65535)) {
    refuse("listen port must be between 1 and 65535, or empty");
  }
  if (settings.mtu && (settings.mtu < 1280 || settings.mtu > 1500)) {
    refuse("MTU must be between 1280 and 1500, or empty");
  }
  settings.peers.forEach((peer, index) => {
    if (!KEY.test(peer.public_key.trim())) {
      refuse(`peer ${index + 1}: public key is not a valid WireGuard key`);
    }
    if (settings.enabled && peer.allowed_ips.length === 0) {
      refuse(`peer ${index + 1}: at least one allowed IP is required`);
    }
  });
  if (!settings.enabled) return;
  if (!settings.private_key) refuse("a private key is required; generate one");
  if (settings.addresses.length === 0) refuse("an address in the VPN is required");
  if (settings.peers.length === 0) refuse("at least one peer is required");
}

export function createWireguard(values: Params, state: DeviceState) {
  const settings = () => values.getWireguardSettings as Settings;
  const host = (endpoint = "") => endpoint.replace(/:\d+$/, "");

  return {
    parseWireguardConfig: ({ text }: Params) => parse(String(text)),
    generateWireguardKey: () => {
      values.getWireguardSettings = { ...settings(), private_key: MASK };
      state.wireguard.publicKey = newKey();
      return state.wireguard.publicKey;
    },
    setWireguardSettings: ({ settings: next }: Params) => {
      const wanted = next as Settings;
      validate(wanted);
      const hadKey = Boolean(settings().private_key);
      if (wanted.private_key && wanted.private_key !== MASK) state.wireguard.publicKey = newKey();
      else if (!hadKey && !wanted.private_key) state.wireguard.publicKey = "";
      values.getWireguardSettings = {
        ...wanted,
        private_key: wanted.private_key ? MASK : "",
        peers: wanted.peers.map(peer => ({
          ...peer,
          preshared_key: peer.preshared_key ? MASK : "",
        })),
      };
      state.wireguard.since = Date.now();
      return null;
    },
    getWireguardStatus: () => {
      const current = settings();
      const up = current.enabled && !state.wireguard.error;
      const elapsed = Date.now() - state.wireguard.since;
      return {
        enabled: current.enabled,
        up,
        publicKey: state.wireguard.publicKey || undefined,
        listenPort: up ? current.listen_port || 51820 : undefined,
        error: current.enabled ? state.wireguard.error || undefined : undefined,
        peers: up
          ? current.peers.map(peer => {
              const name = host(peer.endpoint);
              const answers = Boolean(peer.endpoint) && !/^(missing|silent)/.test(name);
              const shaken = answers && elapsed > HANDSHAKE_MS;
              return {
                name: peer.name || undefined,
                publicKey: peer.public_key,
                endpoint: peer.endpoint || undefined,
                secondsSinceHandshake: shaken
                  ? Math.floor((elapsed - HANDSHAKE_MS) / 1000) % 120
                  : undefined,
                rxBytes: shaken ? Math.floor(elapsed * 41.3) : 0,
                txBytes: shaken ? Math.floor(elapsed * 9.7) : 0,
                unresolvedHost: name.startsWith("missing") ? name : undefined,
                unanswered: name.startsWith("silent") && elapsed > GRACE_MS ? true : undefined,
              };
            })
          : [],
      };
    },
  };
}
