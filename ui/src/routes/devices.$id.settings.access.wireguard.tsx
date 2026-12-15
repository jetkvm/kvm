import { CaretDownIcon } from "@phosphor-icons/react/CaretDown";
import { CaretUpIcon } from "@phosphor-icons/react/CaretUp";
import { ClipboardTextIcon } from "@phosphor-icons/react/ClipboardText";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { useNavigate } from "react-router";

import { Button } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { CopyField } from "@components/CopyField";
import { InfoRow } from "@components/InfoRow";
import { InlineError } from "@components/InlineError";
import { LinkCard, LinkCards } from "@components/LinkCard";
import { WireguardArt } from "@components/LinkCardArt";
import LoadingSpinner from "@components/LoadingSpinner";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import { TextAreaWithLabel } from "@components/TextArea";
import { useCapability, useRTCStore } from "@hooks/stores";
import { useJsonRpc } from "@hooks/useJsonRpc";
import api from "@/api";
import { cx } from "@/cva.config";
import { isOnDevice } from "@/main";
import notifications from "@/notifications";
import { DEVICE_API } from "@/ui.config";
import { formatters } from "@/utils";
import {
  configText,
  fromConfig,
  peerState,
  peerTitle,
  peerTone,
  plainError,
  vpnAddress,
  type PeerState,
  type Tone,
  type WireguardPeer,
  type WireguardPeerStatus,
  type WireguardSettings,
  type WireguardStatus,
} from "@/utils/wireguard";
import { m } from "@localizations/messages.js";
import type { LocalDevice } from "@routes/devices.$id";

const SECRET_MASK = "********";
const STATUS_POLL_CONNECTED_MS = 5000;
const STATUS_POLL_WAITING_MS = 1000;
const CONFIG_EXAMPLE = [
  "[Interface]",
  "Address = 10.8.0.5/24",
  "",
  "[Peer]",
  "PublicKey = …",
  "Endpoint = vpn.example.com:51820",
  "AllowedIPs = 10.8.0.0/24",
].join("\n");

function errorText(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}

const tones: Record<Tone, { dot: string; text: string }> = {
  ok: { dot: "bg-green-500", text: "text-green-700 dark:text-green-400" },
  attention: { dot: "bg-amber-500", text: "text-amber-700 dark:text-amber-400" },
  error: { dot: "bg-red-500", text: "text-danger-ink" },
  idle: { dot: "bg-ink-faint", text: "text-ink-subtle" },
  busy: { dot: "", text: "text-ink-subtle" },
};

function StateLine({ tone, label, hint }: { tone: Tone; label: string; hint?: string }) {
  return (
    <span className="flex flex-wrap items-center gap-x-1.5">
      {tone === "busy" ? (
        <LoadingSpinner className="size-3 text-ink-subtle" />
      ) : (
        <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", tones[tone].dot)} />
      )}
      <span data-testid="wireguard-peer-status" className={cx("font-medium", tones[tone].text)}>
        {label}
      </span>
      {hint && <span data-testid="wireguard-peer-detail">{hint}</span>}
    </span>
  );
}

function stateText(state: PeerState | undefined): { label: string; hint?: string } {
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

function ago(seconds: number) {
  return formatters.timeAgo(new Date(Date.now() - seconds * 1000)) ?? "";
}

export default function SettingsAccessWireguardRoute() {
  const { send } = useJsonRpc();
  const navigate = useNavigate();
  const hasLocalLoopback = useCapability("local_loopback");
  const rpcDataChannel = useRTCStore(state => state.rpcDataChannel);

  const [settings, setSettings] = useState<WireguardSettings | null>(null);
  const [status, setStatus] = useState<WireguardStatus | null>(null);
  const [text, setText] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [openPeers, setOpenPeers] = useState<string[]>([]);
  const [dropping, setDropping] = useState(false);
  const [confirmRemove, setConfirmRemove] = useState(false);
  const [noPassword, setNoPassword] = useState(false);
  const [loopbackOnly, setLoopbackOnly] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);

  const call = useCallback(
    <T,>(method: string, params: unknown = {}) =>
      new Promise<T>((resolve, reject) => {
        send(method, params, resp => {
          if ("error" in resp) {
            const { data, message } = resp.error;
            reject(new Error(typeof data === "string" ? data : message));
            return;
          }
          resolve(resp.result as T);
        }).then(sent => {
          if (!sent) reject(new Error(m.peer_connection_disconnected()));
        });
      }),
    [send],
  );

  const refreshStatus = useCallback(() => {
    call<WireguardStatus>("getWireguardStatus")
      .then(setStatus)
      .catch(() => undefined);
  }, [call]);

  useEffect(() => {
    setBusy(false);
    if (!rpcDataChannel) return;
    call<WireguardSettings>("getWireguardSettings")
      .then(setSettings)
      .catch(e => notifications.error(m.wireguard_load_failed({ error: errorText(e) })));
    refreshStatus();
  }, [call, refreshStatus, rpcDataChannel]);

  const states = (settings?.peers ?? []).map(peer =>
    peerState(
      status?.peers.find(each => each.publicKey === peer.public_key),
      Boolean(peer.endpoint),
    ),
  );
  const connected = states.filter(state => state?.kind === "connected").length;

  useEffect(() => {
    if (!status?.enabled) return;
    const timer = setInterval(
      refreshStatus,
      connected > 0 ? STATUS_POLL_CONNECTED_MS : STATUS_POLL_WAITING_MS,
    );
    return () => clearInterval(timer);
  }, [status?.enabled, connected, refreshStatus]);

  useEffect(() => {
    if (!isOnDevice) return;
    api
      .GET(`${DEVICE_API}/device`)
      .then(res => res.json() as Promise<LocalDevice>)
      .then(device => setNoPassword(device.authMode === "noPassword"))
      .catch(() => setNoPassword(false));
  }, []);

  useEffect(() => {
    if (!hasLocalLoopback) return;
    call<boolean>("getLocalLoopbackOnly")
      .then(setLoopbackOnly)
      .catch(() => undefined);
  }, [call, hasLocalLoopback]);

  const apply = useCallback(
    async (next: WireguardSettings) => {
      setBusy(true);
      setError("");
      try {
        await call("setWireguardSettings", { settings: next });
        const [savedSettings, newStatus] = await Promise.all([
          call<WireguardSettings>("getWireguardSettings"),
          call<WireguardStatus>("getWireguardStatus"),
        ]);
        setSettings(savedSettings);
        setStatus(newStatus);
        return true;
      } catch (e) {
        setError(plainError(errorText(e), next.peers.length));
        return false;
      } finally {
        setBusy(false);
      }
    },
    [call],
  );

  const ownKey = useCallback(async () => {
    if (settings?.private_key) return;
    await call("generateWireguardKey");
    setSettings(current => (current ? { ...current, private_key: SECRET_MASK } : current));
    refreshStatus();
  }, [call, refreshStatus, settings?.private_key]);

  const openText = useCallback(
    async (initial: string) => {
      setError("");
      try {
        await ownKey();
        setText(initial);
      } catch (e) {
        setError(m.wireguard_generate_key_failed({ error: plainError(errorText(e), 0) }));
      }
    },
    [ownKey],
  );

  const applyConfig = useCallback(
    async (config: string) => {
      if (!settings) return;
      setBusy(true);
      setError("");
      let next: WireguardSettings;
      try {
        const parsed = await call<WireguardSettings>("parseWireguardConfig", { text: config });
        if (!parsed.private_key) await ownKey();
        next = fromConfig(parsed, settings);
      } catch (e) {
        setError(m.wireguard_import_failed({ error: plainError(errorText(e), 0) }));
        setBusy(false);
        return;
      }
      if (await apply(next)) setText(null);
      else setText(current => current ?? config);
    },
    [call, apply, ownKey, settings],
  );

  const addFile = useCallback(
    (file: File | undefined) => {
      if (!file) return;
      file
        .text()
        .then(applyConfig)
        .catch(() => setError(m.wireguard_import_file_failed()));
    },
    [applyConfig],
  );

  if (settings === null || status === null) {
    return (
      <SettingsPageHeader title={m.wireguard_title()} description={m.wireguard_description()} />
    );
  }

  const isSetUp = settings.peers.length > 0;
  const errorLine = error && (
    <div data-testid="wireguard-error" className="px-1">
      <InlineError text={error} />
    </div>
  );

  if (text !== null) {
    return (
      <>
        <SettingsPageHeader title={m.wireguard_title()} description={m.wireguard_description()} />
        <SettingsSection>
          <div className="space-y-3">
            <TextAreaWithLabel
              id="wireguard-config"
              label={m.wireguard_import_label()}
              rows={isSetUp ? Math.min(Math.max(text.split("\n").length + 1, 9), 18) : 9}
              className="font-mono text-xs!"
              placeholder={CONFIG_EXAMPLE}
              value={text}
              onChange={e => setText(e.target.value)}
              spellCheck={false}
              autoComplete="off"
              autoCapitalize="off"
              autoFocus
            />
            <div className="flex items-center gap-x-2">
              <Button
                size="SM"
                theme="primary"
                type="button"
                text={isSetUp ? m.wireguard_save_button() : m.wireguard_connect()}
                data-testid="wireguard-save"
                loading={busy}
                disabled={text.trim() === ""}
                onClick={() => applyConfig(text)}
              />
              <Button
                size="SM"
                theme="blank"
                type="button"
                text={m.cancel()}
                data-testid="wireguard-cancel"
                disabled={busy}
                onClick={() => {
                  setError("");
                  setText(null);
                }}
              />
            </div>
          </div>
          {status.publicKey && (
            <SettingsItem
              title={m.wireguard_public_key_title()}
              description={m.wireguard_own_key_description()}
              action={
                <div
                  data-testid="wireguard-public-key"
                  data-value={status.publicKey}
                  className="w-full"
                >
                  <CopyField value={status.publicKey} testId="wireguard-copy-public-key" />
                </div>
              }
            />
          )}
        </SettingsSection>
        {errorLine}
      </>
    );
  }

  if (!isSetUp) {
    return (
      <>
        <SettingsPageHeader title={m.wireguard_title()} description={m.wireguard_description()} />
        <input
          ref={fileInput}
          type="file"
          accept=".conf,.txt,text/plain"
          className="hidden"
          data-testid="wireguard-file"
          onChange={e => {
            const file = e.target.files?.[0];
            e.target.value = "";
            addFile(file);
          }}
        />
        <div
          className={cx(
            "rounded-xl transition-shadow duration-150",
            dropping && "ring-2 ring-accent/60",
          )}
          onDragOver={e => {
            e.preventDefault();
            setDropping(true);
          }}
          onDragLeave={() => setDropping(false)}
          onDrop={e => {
            e.preventDefault();
            setDropping(false);
            addFile(e.dataTransfer.files[0]);
          }}
        >
          <LinkCards>
            <LinkCard
              onClick={() => fileInput.current?.click()}
              loading={busy}
              testId="wireguard-add-file"
              title={m.wireguard_add_file()}
              description={m.wireguard_add_file_description()}
              art={<WireguardArt />}
              secondary={
                <Button
                  size="XS"
                  theme="blank"
                  type="button"
                  text={m.wireguard_paste()}
                  LeadingIcon={ClipboardTextIcon}
                  data-testid="wireguard-paste"
                  disabled={busy}
                  onClick={() => void openText("")}
                />
              }
            />
          </LinkCards>
        </div>
        {errorLine}
      </>
    );
  }

  const single = settings.peers.length === 1;
  const peerStatus = (peer: WireguardPeer) =>
    status.peers.find(each => each.publicKey === peer.public_key);
  const address = vpnAddress(settings.addresses);

  const live = settings.enabled && !status.error;

  const overall = (): ReactNode => {
    if (!settings.enabled) return <StateLine tone="idle" label={m.wireguard_status_off()} />;
    if (status.error) return <StateLine tone="error" label={m.wireguard_status_failed()} />;
    if (single) {
      return <StateLine tone={peerTone(states[0])} {...stateText(states[0])} />;
    }
    return (
      <StateLine
        tone={connected > 0 ? "ok" : "idle"}
        label={m.wireguard_status_some({ connected, total: settings.peers.length })}
      />
    );
  };

  return (
    <>
      <SettingsPageHeader
        title={m.wireguard_title()}
        description={m.wireguard_description()}
        action={
          <Button
            size="SM"
            theme="light"
            type="button"
            text={m.wireguard_edit()}
            data-testid="wireguard-edit"
            disabled={busy}
            onClick={() => void openText(configText(settings))}
          />
        }
      />

      <SettingsSection>
        <div data-testid={single ? "wireguard-peer" : undefined}>
          <SettingsItem
            title={
              single
                ? (peerTitle(settings.peers[0]) ?? m.wireguard_server_fallback())
                : m.wireguard_title()
            }
            description={overall()}
            loading={busy}
          >
            <Switch
              aria-label={m.wireguard_enable_title()}
              data-testid="wireguard-enabled"
              checked={settings.enabled}
              disabled={busy}
              onChange={e => void apply({ ...settings, enabled: e.target.checked })}
            />
          </SettingsItem>
        </div>
        {settings.enabled && status.error && (
          <div data-testid="wireguard-tunnel-error">
            <InlineError
              text={m.wireguard_error({ error: plainError(status.error, settings.peers.length) })}
            />
          </div>
        )}
        {settings.enabled && address && (
          <SettingsItem
            title={m.wireguard_address_title()}
            description={m.wireguard_address_description()}
            action={
              <div className="w-48 max-w-full">
                <CopyField value={address} testId="wireguard-copy-address" />
              </div>
            }
          />
        )}
        {settings.enabled && noPassword && (
          <SettingsItem
            title={m.wireguard_no_password_title()}
            description={m.wireguard_no_password()}
            action={
              <Button
                size="SM"
                theme="light"
                type="button"
                text={m.wireguard_set_password()}
                onClick={() => navigate("..")}
              />
            }
          />
        )}
        {settings.enabled && loopbackOnly && (
          <SettingsItem
            title={m.wireguard_loopback_title()}
            description={m.wireguard_loopback_only()}
            action={
              <Button
                size="SM"
                theme="light"
                type="button"
                text={m.wireguard_open_developer()}
                onClick={() => navigate("../../developer")}
              />
            }
          />
        )}
        {!settings.enabled && (
          <SettingsItem
            title={m.wireguard_remove_title()}
            description={m.wireguard_remove_description()}
            action={
              <Button
                size="SM"
                theme="lightDanger"
                type="button"
                text={m.wireguard_remove()}
                data-testid="wireguard-remove"
                disabled={busy}
                onClick={() => setConfirmRemove(true)}
              />
            }
          />
        )}
      </SettingsSection>
      {errorLine}

      {!single && (
        <SettingsSection title={m.wireguard_peers_title()}>
          {settings.peers.map((peer, index) => {
            const open = openPeers.includes(peer.public_key);
            const toggle = () =>
              setOpenPeers(keys =>
                open ? keys.filter(key => key !== peer.public_key) : [...keys, peer.public_key],
              );
            return (
              <div key={peer.public_key} data-testid="wireguard-peer">
                <div className="cursor-pointer" onClick={toggle}>
                  <SettingsItem
                    title={peerTitle(peer) ?? m.wireguard_peer_title({ number: index + 1 })}
                    description={
                      live ? (
                        <StateLine tone={peerTone(states[index])} {...stateText(states[index])} />
                      ) : undefined
                    }
                    action={
                      <Button
                        size="XS"
                        theme="blank"
                        type="button"
                        LeadingIcon={open ? CaretUpIcon : CaretDownIcon}
                        aria-label={open ? m.hide() : m.show()}
                        aria-expanded={open}
                      />
                    }
                  />
                </div>
                {open && (
                  <div className="mt-3 space-y-2.5">
                    <PeerDetails peer={peer} status={peerStatus(peer)} live={live} />
                  </div>
                )}
              </div>
            );
          })}
        </SettingsSection>
      )}

      <SettingsSection title={m.wireguard_details_title()}>
        <div className="space-y-2.5">
          {single && (
            <PeerDetails
              server
              peer={settings.peers[0]}
              status={peerStatus(settings.peers[0])}
              live={live}
            />
          )}
          <InfoRow label={m.wireguard_addresses_label()}>{settings.addresses.join(", ")}</InfoRow>
          {status.listenPort ? (
            <InfoRow label={m.wireguard_listen_port_label()}>{status.listenPort}</InfoRow>
          ) : null}
          {settings.mtu ? <InfoRow label={m.wireguard_mtu_label()}>{settings.mtu}</InfoRow> : null}
        </div>
        {status.publicKey && (
          <SettingsItem
            title={m.wireguard_public_key_title()}
            description={m.wireguard_public_key_description()}
            action={
              <div className="w-full">
                <CopyField value={status.publicKey} testId="wireguard-copy-public-key" />
              </div>
            }
          />
        )}
      </SettingsSection>

      <ConfirmDialog
        open={confirmRemove}
        onClose={() => setConfirmRemove(false)}
        title={m.wireguard_remove_confirm_title()}
        description={m.wireguard_remove_confirm_description()}
        variant="danger"
        confirmText={m.wireguard_remove()}
        onConfirm={() => {
          setConfirmRemove(false);
          void apply({
            enabled: false,
            private_key: settings.private_key,
            addresses: [],
            listen_port: 0,
            mtu: 0,
            peers: [],
          });
        }}
      />
    </>
  );
}

function PeerDetails({
  peer,
  status,
  live,
  server = false,
}: {
  server?: boolean;
  peer: WireguardPeer;
  status?: WireguardPeerStatus;
  live: boolean;
}) {
  const endpoint = status?.endpoint ?? peer.endpoint;
  return (
    <>
      {endpoint && <InfoRow label={m.wireguard_peer_endpoint_label()}>{endpoint}</InfoRow>}
      <InfoRow
        label={server ? m.wireguard_server_public_key_label() : m.wireguard_peer_public_key_label()}
      >
        <span className="font-mono text-xs">{peer.public_key}</span>
      </InfoRow>
      {live && (
        <>
          <InfoRow label={m.wireguard_last_handshake_label()}>
            {status?.secondsSinceHandshake !== undefined
              ? ago(status.secondsSinceHandshake)
              : m.wireguard_never()}
          </InfoRow>
          <InfoRow label={m.wireguard_received_label()}>
            {formatters.bytes(status?.rxBytes ?? 0, 1)}
          </InfoRow>
          <InfoRow label={m.wireguard_sent_label()}>
            {formatters.bytes(status?.txBytes ?? 0, 1)}
          </InfoRow>
        </>
      )}
      <InfoRow label={m.wireguard_peer_allowed_ips_label()}>{peer.allowed_ips.join(", ")}</InfoRow>
      <InfoRow label={m.wireguard_peer_keepalive_label()}>
        {peer.persistent_keepalive
          ? m.wireguard_seconds({ seconds: peer.persistent_keepalive })
          : m.wireguard_status_off()}
      </InfoRow>
    </>
  );
}
