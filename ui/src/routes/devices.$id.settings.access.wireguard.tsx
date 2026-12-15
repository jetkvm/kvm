import { useCallback, useEffect, useRef, useState } from "react";
import { LuCopy, LuPlus, LuTrash2 } from "react-icons/lu";
import { Link } from "react-router";

import { Button } from "@components/Button";
import { GridCard } from "@components/Card";
import { Checkbox } from "@components/Checkbox";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { InfoRow } from "@components/InfoRow";
import { InputFieldWithLabel } from "@components/InputField";
import LoadingSpinner from "@components/LoadingSpinner";
import { NestedSettingsGroup } from "@components/NestedSettingsGroup";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSectionHeader } from "@components/SettingsSectionHeader";
import { TextAreaWithLabel } from "@components/TextArea";
import { useCopyToClipboard } from "@components/useCopyToClipBoard";
import { useCapability, useRTCStore } from "@hooks/stores";
import { useJsonRpc } from "@hooks/useJsonRpc";
import api from "@/api";
import { isOnDevice } from "@/main";
import notifications from "@/notifications";
import { DEVICE_API } from "@/ui.config";
import { formatters } from "@/utils";
import { m } from "@localizations/messages.js";
import type { LocalDevice } from "@routes/devices.$id";

interface WireguardPeer {
  name?: string;
  public_key: string;
  preshared_key?: string;
  endpoint?: string;
  allowed_ips: string[];
  persistent_keepalive: number;
}

interface WireguardSettings {
  enabled: boolean;
  private_key?: string;
  addresses: string[];
  listen_port?: number;
  mtu?: number;
  peers: WireguardPeer[];
}

interface WireguardPeerStatus {
  name?: string;
  publicKey: string;
  endpoint?: string;
  secondsSinceHandshake?: number;
  rxBytes: number;
  txBytes: number;
  unresolvedHost?: string;
  unanswered?: boolean;
}

interface WireguardStatus {
  enabled: boolean;
  up: boolean;
  publicKey?: string;
  listenPort?: number;
  error?: string;
  peers: WireguardPeerStatus[];
}

const SECRET_MASK = "********";
const RECENT_HANDSHAKE_SEC = 180;
const STATUS_POLL_CONNECTED_MS = 5000;
const STATUS_POLL_WAITING_MS = 1000;
const DEFAULT_KEEPALIVE = 25;

interface PeerForm {
  name: string;
  publicKey: string;
  presharedKey: string;
  endpoint: string;
  allowedIPs: string;
  keepalive: string;
}

interface Form {
  enabled: boolean;
  privateKey: string;
  addresses: string;
  listenPort: string;
  mtu: string;
  peers: PeerForm[];
}

const emptyPeer: PeerForm = {
  name: "",
  publicKey: "",
  presharedKey: "",
  endpoint: "",
  allowedIPs: "",
  keepalive: String(DEFAULT_KEEPALIVE),
};

function splitList(text: string) {
  return text.split(/[\s,]+/).filter(Boolean);
}

function toForm(settings: WireguardSettings): Form {
  return {
    enabled: settings.enabled,
    privateKey: settings.private_key ?? "",
    addresses: (settings.addresses ?? []).join(", "),
    listenPort: settings.listen_port ? String(settings.listen_port) : "",
    mtu: settings.mtu ? String(settings.mtu) : "",
    peers: (settings.peers ?? []).map(peer => ({
      name: peer.name ?? "",
      publicKey: peer.public_key,
      presharedKey: peer.preshared_key ?? "",
      endpoint: peer.endpoint ?? "",
      allowedIPs: (peer.allowed_ips ?? []).join(", "),
      keepalive: String(peer.persistent_keepalive ?? 0),
    })),
  };
}

function fromForm(form: Form): WireguardSettings {
  return {
    enabled: form.enabled,
    private_key: form.privateKey,
    addresses: splitList(form.addresses),
    listen_port: Number(form.listenPort) || 0,
    mtu: Number(form.mtu) || 0,
    peers: form.peers.map(peer => ({
      name: peer.name.trim(),
      public_key: peer.publicKey.trim(),
      preshared_key: peer.presharedKey.trim(),
      endpoint: peer.endpoint.trim(),
      allowed_ips: splitList(peer.allowedIPs),
      persistent_keepalive: Number(peer.keepalive) || 0,
    })),
  };
}

function isConnected(peer?: WireguardPeerStatus) {
  return (
    peer?.secondsSinceHandshake !== undefined && peer.secondsSinceHandshake < RECENT_HANDSHAKE_SEC
  );
}

function errorText(error: unknown) {
  const text = error instanceof Error ? error.message : String(error);
  return text.charAt(0).toUpperCase() + text.slice(1);
}

export default function SettingsAccessWireguardRoute() {
  const { send } = useJsonRpc();
  const hasLocalLoopback = useCapability("local_loopback");
  const { copy } = useCopyToClipboard();
  const rpcDataChannel = useRTCStore(state => state.rpcDataChannel);

  const [settings, setSettings] = useState<WireguardSettings | null>(null);
  const [status, setStatus] = useState<WireguardStatus | null>(null);
  const [form, setForm] = useState<Form | null>(null);
  const [adding, setAdding] = useState(false);
  const [pasteText, setPasteText] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [confirmRemove, setConfirmRemove] = useState(false);
  const [confirmNewKey, setConfirmNewKey] = useState(false);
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

  const connected = status?.peers.some(isConnected) ?? false;
  useEffect(() => {
    if (!status?.enabled) return;
    const timer = setInterval(
      refreshStatus,
      connected ? STATUS_POLL_CONNECTED_MS : STATUS_POLL_WAITING_MS,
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
        setError(errorText(e));
        return false;
      } finally {
        setBusy(false);
      }
    },
    [call],
  );

  const openForm = useCallback(
    async (next: Form) => {
      if (next.privateKey !== "") {
        setForm(next);
        return;
      }
      try {
        await call("generateWireguardKey");
        setSettings(current => (current ? { ...current, private_key: SECRET_MASK } : current));
        refreshStatus();
        setForm({ ...next, privateKey: SECRET_MASK });
      } catch (e) {
        setError(m.wireguard_generate_key_failed({ error: errorText(e) }));
      }
    },
    [call, refreshStatus],
  );

  const addConfig = useCallback(
    async (text: string) => {
      setBusy(true);
      setError("");
      let next: WireguardSettings;
      try {
        const parsed = await call<WireguardSettings>("parseWireguardConfig", { text });
        next = {
          enabled: true,
          private_key: parsed.private_key || settings?.private_key || "",
          addresses: parsed.addresses?.length ? parsed.addresses : (settings?.addresses ?? []),
          listen_port: parsed.listen_port ?? 0,
          mtu: parsed.mtu ?? 0,
          peers: parsed.peers ?? [],
        };
      } catch (e) {
        setError(m.wireguard_import_failed({ error: errorText(e) }));
        setBusy(false);
        return;
      }
      setPasteText(null);
      if (await apply(next)) setAdding(false);
      else await openForm(toForm(next));
    },
    [call, apply, openForm, settings],
  );

  const newKey = useCallback(async () => {
    setConfirmNewKey(false);
    setBusy(true);
    setError("");
    try {
      await call("generateWireguardKey");
      setSettings(current => (current ? { ...current, private_key: SECRET_MASK } : current));
      setForm(current => (current ? { ...current, privateKey: SECRET_MASK } : current));
      refreshStatus();
    } catch (e) {
      setError(m.wireguard_generate_key_failed({ error: errorText(e) }));
    } finally {
      setBusy(false);
    }
  }, [call, refreshStatus]);

  const copyPublicKey = useCallback(async () => {
    if (await copy(status?.publicKey ?? "")) notifications.success(m.wireguard_copied());
  }, [copy, status?.publicKey]);

  if (settings === null || status === null) {
    return (
      <div className="space-y-4">
        <SettingsPageHeader title={m.wireguard_title()} description={m.wireguard_description()} />
        <div className="flex items-center justify-center py-8">
          <LoadingSpinner className="h-6 w-6 text-blue-500" />
        </div>
      </div>
    );
  }

  const isSetUp = settings.peers.length > 0;
  const errorLine = error && (
    <p data-testid="wireguard-error" className="text-sm text-red-600 dark:text-red-400">
      {error}
    </p>
  );

  if (form) {
    return (
      <div className="space-y-4">
        <SettingsPageHeader title={m.wireguard_title()} description={m.wireguard_description()} />
        <SettingsForm
          form={form}
          publicKey={form.privateKey === SECRET_MASK ? status.publicKey : undefined}
          onChange={setForm}
          onCopyPublicKey={copyPublicKey}
          onNewKey={() => (isSetUp ? setConfirmNewKey(true) : newKey())}
        />
        {errorLine}
        <div className="flex items-center gap-x-2">
          <Button
            size="SM"
            theme="primary"
            type="button"
            text={isSetUp ? m.wireguard_save_button() : m.wireguard_connect()}
            data-testid="wireguard-save"
            loading={busy}
            onClick={async () => {
              if (await apply(fromForm(form))) setForm(null);
            }}
          />
          <Button
            size="SM"
            theme="light"
            type="button"
            text={m.cancel()}
            data-testid="wireguard-cancel"
            disabled={busy}
            onClick={() => {
              setError("");
              setForm(null);
            }}
          />
        </div>
        <ConfirmDialog
          open={confirmNewKey}
          onClose={() => setConfirmNewKey(false)}
          title={m.wireguard_regenerate_confirm_title()}
          description={m.wireguard_regenerate_confirm_description()}
          variant="warning"
          confirmText={m.wireguard_regenerate_key()}
          onConfirm={newKey}
        />
      </div>
    );
  }

  const peerStatus = new Map(status.peers.map(peer => [peer.publicKey, peer]));

  return (
    <div className="space-y-4">
      <SettingsPageHeader title={m.wireguard_title()} description={m.wireguard_description()} />

      <SettingsItem title={m.wireguard_enable_title()}>
        <Checkbox
          aria-label={m.wireguard_enable_title()}
          data-testid="wireguard-enabled"
          checked={isSetUp ? settings.enabled : adding}
          disabled={busy}
          onChange={async e => {
            setError("");
            setPasteText(null);
            if (!isSetUp) {
              setAdding(e.target.checked);
              return;
            }
            const next = { ...settings, enabled: e.target.checked };
            if (!(await apply(next))) await openForm(toForm(next));
          }}
        />
      </SettingsItem>

      {!isSetUp && adding && (
        <>
          <input
            ref={fileInput}
            type="file"
            accept=".conf,.txt,text/plain"
            className="hidden"
            data-testid="wireguard-file"
            onChange={e => {
              const file = e.target.files?.[0];
              e.target.value = "";
              if (!file) return;
              file
                .text()
                .then(addConfig)
                .catch(() => setError(m.wireguard_import_file_failed()));
            }}
          />
          {pasteText === null ? (
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="SM"
                theme="primary"
                type="button"
                text={m.wireguard_add_file()}
                data-testid="wireguard-add-file"
                loading={busy}
                onClick={() => fileInput.current?.click()}
              />
              <Button
                size="SM"
                theme="light"
                type="button"
                text={m.wireguard_paste()}
                data-testid="wireguard-paste"
                disabled={busy}
                onClick={() => setPasteText("")}
              />
              <Button
                size="SM"
                theme="light"
                type="button"
                text={m.wireguard_manual()}
                data-testid="wireguard-manual"
                disabled={busy}
                onClick={() =>
                  openForm({
                    enabled: true,
                    privateKey: settings.private_key ?? "",
                    addresses: "",
                    listenPort: "",
                    mtu: "",
                    peers: [{ ...emptyPeer }],
                  })
                }
              />
            </div>
          ) : (
            <>
              <TextAreaWithLabel
                id="wireguard-paste-text"
                label={m.wireguard_import_label()}
                rows={10}
                className="font-mono text-xs"
                placeholder={"[Interface]\nPrivateKey = …\nAddress = 10.8.0.5/24\n\n[Peer]\n…"}
                value={pasteText}
                onChange={e => setPasteText(e.target.value)}
                spellCheck={false}
                autoComplete="off"
                autoFocus
              />
              <div className="flex items-center gap-x-2">
                <Button
                  size="SM"
                  theme="primary"
                  type="button"
                  text={m.wireguard_connect()}
                  data-testid="wireguard-paste-connect"
                  loading={busy}
                  disabled={pasteText.trim() === ""}
                  onClick={() => addConfig(pasteText)}
                />
                <Button
                  size="SM"
                  theme="light"
                  type="button"
                  text={m.cancel()}
                  disabled={busy}
                  onClick={() => {
                    setError("");
                    setPasteText(null);
                  }}
                />
              </div>
            </>
          )}
        </>
      )}

      {errorLine}
      {status.error && (
        <p data-testid="wireguard-tunnel-error" className="text-sm text-red-600 dark:text-red-400">
          {m.wireguard_error({ error: status.error })}
        </p>
      )}
      {settings.enabled && (
        <>
          {noPassword && (
            <Warning text={m.wireguard_no_password()} to=".." link={m.wireguard_set_password()} />
          )}
          {loopbackOnly && (
            <Warning
              text={m.wireguard_loopback_only()}
              to="../../advanced"
              link={m.wireguard_open_advanced()}
            />
          )}

          <GridCard>
            <div className="space-y-2 p-4 text-black dark:text-white">
              {settings.peers.map((peer, index) => (
                <PeerRow
                  key={peer.public_key}
                  first={index === 0}
                  title={
                    peer.name || peer.endpoint || m.wireguard_peer_title({ number: index + 1 })
                  }
                  endpoint={peer.name ? peer.endpoint : undefined}
                  status={peerStatus.get(peer.public_key)}
                  dials={Boolean(peer.endpoint)}
                />
              ))}
              <InfoRow label={m.wireguard_addresses_label()}>
                {settings.addresses.join(", ")}
              </InfoRow>
              {status.publicKey && (
                <InfoRow label={m.wireguard_public_key_title()} className="font-mono text-[13px]">
                  <button
                    type="button"
                    title={m.wireguard_copy()}
                    data-testid="wireguard-copy-public-key"
                    className="inline-flex cursor-pointer items-center gap-x-2 text-right hover:text-blue-700 dark:hover:text-blue-400"
                    onClick={copyPublicKey}
                  >
                    {status.publicKey}
                    <LuCopy className="h-3.5 w-3.5 shrink-0" />
                  </button>
                </InfoRow>
              )}
            </div>
          </GridCard>

          <div className="flex items-center gap-x-2">
            <Button
              size="SM"
              theme="light"
              type="button"
              text={m.wireguard_edit()}
              data-testid="wireguard-edit"
              disabled={busy}
              onClick={() => {
                setError("");
                openForm(toForm(settings));
              }}
            />
            <Button
              size="SM"
              theme="light"
              type="button"
              text={m.wireguard_peer_remove()}
              data-testid="wireguard-remove"
              LeadingIcon={LuTrash2}
              disabled={busy}
              onClick={() => setConfirmRemove(true)}
            />
          </div>
        </>
      )}

      <ConfirmDialog
        open={confirmRemove}
        onClose={() => setConfirmRemove(false)}
        title={m.wireguard_remove_confirm_title()}
        description={m.wireguard_remove_confirm_description()}
        variant="danger"
        confirmText={m.wireguard_peer_remove()}
        onConfirm={() => {
          setConfirmRemove(false);
          apply({
            enabled: false,
            private_key: settings.private_key,
            addresses: [],
            listen_port: 0,
            mtu: 0,
            peers: [],
          });
        }}
      />
    </div>
  );
}

function Warning({ text, to, link }: { text: string; to: string; link: string }) {
  return (
    <p className="text-sm text-amber-700 dark:text-amber-400">
      {text}{" "}
      <Link to={to} relative="path" className="font-medium underline">
        {link}
      </Link>
    </p>
  );
}

function PeerRow({
  first,
  title,
  endpoint,
  status,
  dials,
}: {
  first: boolean;
  title: string;
  endpoint?: string;
  status?: WireguardPeerStatus;
  dials: boolean;
}) {
  const tone = {
    green: "bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-400",
    amber: "bg-amber-100 text-amber-700 dark:bg-amber-900/30 dark:text-amber-400",
    slate: "bg-slate-100 text-slate-600 dark:bg-slate-700 dark:text-slate-400",
  };
  let state: { className: string; label: string; hint?: string } | undefined;
  if (!status) {
    state = undefined;
  } else if (status.unresolvedHost) {
    state = {
      className: tone.amber,
      label: m.wireguard_peer_not_found(),
      hint: m.wireguard_peer_not_found_hint({ host: status.unresolvedHost }),
    };
  } else if (isConnected(status)) {
    state = { className: tone.green, label: m.wireguard_status_connected() };
  } else if (status.unanswered) {
    state = {
      className: tone.amber,
      label: m.wireguard_peer_no_answer(),
      hint: m.wireguard_peer_no_answer_hint(),
    };
  } else if (status.secondsSinceHandshake !== undefined) {
    state = {
      className: tone.slate,
      label: m.wireguard_peer_last_seen({
        time: formatters.timeAgo(new Date(Date.now() - status.secondsSinceHandshake * 1000)) ?? "",
      }),
    };
  } else if (dials) {
    state = { className: tone.slate, label: m.wireguard_status_connecting() };
  } else {
    state = { className: tone.slate, label: m.wireguard_peer_not_connected() };
  }
  const detail = state?.hint ?? endpoint;

  return (
    <div
      data-testid="wireguard-peer"
      className={first ? "pb-1" : "border-t border-slate-800/10 pt-2 pb-1 dark:border-slate-300/20"}
    >
      <div className="flex items-center justify-between gap-x-4">
        <span className="min-w-0 truncate text-sm font-semibold">{title}</span>
        {state && (
          <span
            data-testid="wireguard-peer-status"
            className={`shrink-0 rounded-full px-2 py-0.5 text-xs font-medium ${state.className}`}
          >
            {state.label}
          </span>
        )}
      </div>
      {detail && (
        <div
          data-testid="wireguard-peer-detail"
          className="text-xs break-all text-slate-600 dark:text-slate-400"
        >
          {detail}
        </div>
      )}
    </div>
  );
}

function SettingsForm({
  form,
  publicKey,
  onChange,
  onCopyPublicKey,
  onNewKey,
}: {
  form: Form;
  publicKey?: string;
  onChange: (form: Form) => void;
  onCopyPublicKey: () => void;
  onNewKey: () => void;
}) {
  const updatePeer = (index: number, changes: Partial<PeerForm>) =>
    onChange({
      ...form,
      peers: form.peers.map((peer, i) => (i === index ? { ...peer, ...changes } : peer)),
    });

  return (
    <>
      <SettingsSectionHeader title={m.wireguard_interface_title()} />
      {publicKey && (
        <div className="space-y-1">
          <div className="text-[13px] font-semibold">{m.wireguard_public_key_title()}</div>
          <div className="flex items-center gap-x-2">
            <code
              data-testid="wireguard-public-key"
              className="min-w-0 flex-1 truncate rounded-sm bg-slate-100 px-2 py-1 font-mono text-[13px] dark:bg-slate-800"
            >
              {publicKey}
            </code>
            <Button
              size="XS"
              theme="light"
              type="button"
              text={m.wireguard_copy()}
              LeadingIcon={LuCopy}
              onClick={onCopyPublicKey}
            />
            <Button
              size="XS"
              theme="light"
              type="button"
              text={m.wireguard_regenerate_key()}
              data-testid="wireguard-new-key"
              onClick={onNewKey}
            />
          </div>
        </div>
      )}
      <InputFieldWithLabel
        size="SM"
        id="wireguard-addresses"
        label={m.wireguard_addresses_label()}
        placeholder="10.8.0.5/24"
        value={form.addresses}
        onChange={e => onChange({ ...form, addresses: e.target.value })}
        spellCheck={false}
      />
      <div className="grid grid-cols-2 gap-x-4">
        <InputFieldWithLabel
          size="SM"
          type="number"
          min={1}
          max={65535}
          id="wireguard-listen-port"
          label={m.wireguard_listen_port_label()}
          placeholder={m.wireguard_listen_port_placeholder()}
          value={form.listenPort}
          onChange={e => onChange({ ...form, listenPort: e.target.value })}
        />
        <InputFieldWithLabel
          size="SM"
          type="number"
          min={1280}
          max={1500}
          id="wireguard-mtu"
          label={m.wireguard_mtu_label()}
          placeholder="1420"
          value={form.mtu}
          onChange={e => onChange({ ...form, mtu: e.target.value })}
        />
      </div>

      <SettingsSectionHeader title={m.wireguard_peers_title()} />
      {form.peers.map((peer, index) => (
        <NestedSettingsGroup key={index}>
          <div className="flex items-center justify-between">
            <span className="text-sm font-medium">
              {peer.name.trim() || m.wireguard_peer_title({ number: index + 1 })}
            </span>
            <Button
              size="XS"
              theme="light"
              type="button"
              text={m.wireguard_peer_remove()}
              data-testid="wireguard-remove-peer"
              LeadingIcon={LuTrash2}
              onClick={() => onChange({ ...form, peers: form.peers.filter((_, i) => i !== index) })}
            />
          </div>
          <div className="grid grid-cols-2 gap-x-4">
            <InputFieldWithLabel
              size="SM"
              id={`wireguard-peer-${index}-name`}
              label={m.wireguard_peer_name_label()}
              placeholder={m.wireguard_peer_name_placeholder()}
              value={peer.name}
              onChange={e => updatePeer(index, { name: e.target.value })}
            />
            <InputFieldWithLabel
              size="SM"
              id={`wireguard-peer-${index}-endpoint`}
              label={m.wireguard_peer_endpoint_label()}
              placeholder="vpn.example.com:51820"
              value={peer.endpoint}
              onChange={e => updatePeer(index, { endpoint: e.target.value })}
              spellCheck={false}
            />
          </div>
          <InputFieldWithLabel
            size="SM"
            id={`wireguard-peer-${index}-public-key`}
            label={m.wireguard_peer_public_key_label()}
            className="font-mono"
            value={peer.publicKey}
            onChange={e => updatePeer(index, { publicKey: e.target.value })}
            spellCheck={false}
            autoComplete="off"
          />
          <div className="grid grid-cols-2 gap-x-4">
            <InputFieldWithLabel
              size="SM"
              id={`wireguard-peer-${index}-allowed-ips`}
              label={m.wireguard_peer_allowed_ips_label()}
              placeholder="10.8.0.0/24"
              value={peer.allowedIPs}
              onChange={e => updatePeer(index, { allowedIPs: e.target.value })}
              spellCheck={false}
            />
            <InputFieldWithLabel
              size="SM"
              type="number"
              min={0}
              max={65535}
              id={`wireguard-peer-${index}-keepalive`}
              label={m.wireguard_peer_keepalive_label()}
              value={peer.keepalive}
              onChange={e => updatePeer(index, { keepalive: e.target.value })}
            />
          </div>
          <InputFieldWithLabel
            size="SM"
            type="password"
            id={`wireguard-peer-${index}-preshared-key`}
            label={m.wireguard_peer_preshared_key_label()}
            placeholder={m.wireguard_optional()}
            className="font-mono"
            value={peer.presharedKey}
            onChange={e => updatePeer(index, { presharedKey: e.target.value })}
            autoComplete="new-password"
          />
        </NestedSettingsGroup>
      ))}
      <div>
        <Button
          size="SM"
          theme="light"
          type="button"
          text={m.wireguard_peer_add()}
          data-testid="wireguard-add-peer"
          LeadingIcon={LuPlus}
          onClick={() => onChange({ ...form, peers: [...form.peers, { ...emptyPeer }] })}
        />
      </div>
    </>
  );
}
