import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { test } from "node:test";
const require = createRequire(new URL("../package.json", import.meta.url));
const ts = require("typescript");

const source = readFileSync(new URL("../src/utils/wireguard.ts", import.meta.url), "utf8");
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 },
});
const { configText, fromConfig, peerState, peerTitle, plainError, vpnAddress } = await import(
  `data:text/javascript;base64,${Buffer.from(outputText).toString("base64")}`
);

const stored = {
  enabled: true,
  private_key: "********",
  addresses: ["10.8.0.5/24", "fd00:8::5/64"],
  listen_port: 51821,
  mtu: 1380,
  peers: [
    {
      name: "Office",
      public_key: "office=",
      preshared_key: "********",
      endpoint: "vpn.example.com:51820",
      allowed_ips: ["10.8.0.0/24", "fd00:8::/64"],
      persistent_keepalive: 25,
    },
    { public_key: "laptop=", allowed_ips: ["10.8.0.7/32"], persistent_keepalive: 0 },
  ],
};

test("the stored setup is written as a config with the secrets masked and no empty options", () => {
  assert.equal(
    configText(stored),
    [
      "[Interface]",
      "PrivateKey = ********",
      "Address = 10.8.0.5/24, fd00:8::5/64",
      "ListenPort = 51821",
      "MTU = 1380",
      "",
      "[Peer]",
      "PublicKey = office=",
      "PresharedKey = ********",
      "Endpoint = vpn.example.com:51820",
      "AllowedIPs = 10.8.0.0/24, fd00:8::/64",
      "PersistentKeepalive = 25",
      "",
      "[Peer]",
      "PublicKey = laptop=",
      "AllowedIPs = 10.8.0.7/32",
      "",
    ].join("\n"),
  );
  assert.equal(configText({ enabled: false, addresses: [], peers: [] }), "[Interface]\n");
});

test("a first config turns WireGuard on and takes the key of the JetKVM when it has none", () => {
  const parsed = { enabled: false, addresses: ["10.8.0.5/24"], peers: [stored.peers[1]] };
  const next = fromConfig(parsed, {
    enabled: false,
    private_key: "********",
    addresses: [],
    peers: [],
  });
  assert.equal(next.enabled, true);
  assert.equal(next.private_key, "********");
  assert.equal(fromConfig({ ...parsed, private_key: "own=" }, stored).private_key, "own=");
});

test("an edited config keeps the off state, the names of peers that stay, and drops what the text dropped", () => {
  const parsed = {
    enabled: false,
    private_key: "********",
    addresses: ["10.9.0.5/24"],
    peers: [
      { ...stored.peers[0], name: undefined },
      { public_key: "new=", allowed_ips: [], persistent_keepalive: 0 },
    ],
  };
  const next = fromConfig(parsed, { ...stored, enabled: false });
  assert.equal(next.enabled, false);
  assert.deepEqual(next.addresses, ["10.9.0.5/24"]);
  assert.equal(next.listen_port, 0);
  assert.equal(next.mtu, 0);
  assert.deepEqual(
    next.peers.map(peer => peer.name),
    ["Office", ""],
  );
});

test("an error of the only server does not name it as peer 1", () => {
  assert.equal(
    plainError("peer 1: public key is not a valid WireGuard key", 1),
    "Public key is not a valid WireGuard key",
  );
  assert.equal(
    plainError("peer 1: public key is not a valid WireGuard key", 2),
    "Peer 1: public key is not a valid WireGuard key",
  );
  assert.equal(
    plainError("peer 12: at least one allowed IP is required", 1).startsWith("Peer 12"),
    true,
  );
});

test("the address to show is the first IPv4 address without its prefix length", () => {
  assert.equal(vpnAddress(["fd00:8::5/64", "10.8.0.5/24"]), "10.8.0.5");
  assert.equal(vpnAddress(["fd00:8::5/64"]), "fd00:8::5");
  assert.equal(vpnAddress(["10.8.0.5"]), "10.8.0.5");
  assert.equal(vpnAddress([]), undefined);
});

test("a peer is named by its name, else by the host of its endpoint, else by its first allowed IP", () => {
  assert.equal(peerTitle({ name: "Office", endpoint: "vpn.example.com:51820" }), "Office");
  assert.equal(peerTitle({ name: "", endpoint: "vpn.example.com:51820" }), "vpn.example.com");
  assert.equal(peerTitle({ endpoint: "[2001:db8::1]:51820" }), "2001:db8::1");
  assert.equal(peerTitle({ endpoint: "203.0.113.7:51820" }), "203.0.113.7");
  assert.equal(peerTitle({ allowed_ips: ["10.8.0.7/32"] }), "10.8.0.7/32");
  assert.equal(peerTitle({ allowed_ips: [] }), undefined);
});

test("the state of a peer: a name that does not resolve wins, then a recent handshake", () => {
  const base = { publicKey: "k", rxBytes: 0, txBytes: 0 };
  assert.equal(peerState(undefined, true), undefined);
  assert.deepEqual(
    peerState({ ...base, unresolvedHost: "vpn.example.com", secondsSinceHandshake: 5 }, true),
    { kind: "not-found", host: "vpn.example.com" },
  );
  assert.deepEqual(peerState({ ...base, secondsSinceHandshake: 179, unanswered: true }, true), {
    kind: "connected",
  });
  assert.deepEqual(peerState({ ...base, secondsSinceHandshake: 180, unanswered: true }, true), {
    kind: "no-answer",
  });
  assert.deepEqual(peerState({ ...base, secondsSinceHandshake: 900 }, true), {
    kind: "last-seen",
    seconds: 900,
  });
  assert.deepEqual(peerState(base, true), { kind: "connecting" });
  assert.deepEqual(peerState(base, false), { kind: "waiting" });
});
