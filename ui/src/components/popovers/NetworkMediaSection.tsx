import { EyeIcon } from "@phosphor-icons/react/Eye";
import { EyeSlashIcon } from "@phosphor-icons/react/EyeSlash";
import { FolderIcon } from "@phosphor-icons/react/Folder";
import { FolderOpenIcon } from "@phosphor-icons/react/FolderOpen";
import { TrashIcon } from "@phosphor-icons/react/Trash";
import { useEffect, useRef, useState } from "react";

import notifications from "@/notifications";
import { formatters } from "@/utils";
import { Button } from "@components/Button";
import { CheckboxWithLabel } from "@components/Checkbox";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { InlineError } from "@components/InlineError";
import InputField from "@components/InputField";
import { Select } from "@components/Select";
import { SplitButtonCaret, SplitButtonGroup, SplitButtonPrimary } from "@components/SplitButton";
import { RemoteVirtualMediaState, useRTCStore } from "@hooks/stores";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";

type Mode = RemoteVirtualMediaState["mode"];

export interface NetworkMediaSettings {
  protocol: "auto" | "smb3" | "smb2";
  server: string;
  share: string;
  path: string;
  username: string;
  password: string;
  domain: string;
}

interface NetworkMediaEntry {
  name: string;
  folder: boolean;
  size: number;
}

// The device sends this in place of a saved password, as for MQTT; sending it
// back mounts with the saved one.
const PASSWORD_MASK = "********";

const EMPTY: NetworkMediaSettings = {
  protocol: "auto",
  server: "",
  share: "",
  path: "",
  username: "",
  password: "",
  domain: "",
};

const rowTitle = "truncate text-[13px] leading-5 font-medium text-ink";
const rowDetail = "truncate text-[12.5px] leading-5 text-ink-muted tabular-nums";
const listRow = "flex w-full items-center gap-x-3 px-3.5 py-2 text-left";
const modeLabel = (mode: Mode) => (mode === "Disk" ? m.mount_mode_disk() : m.mount_mode_cdrom());
const modeOf = (name: string): Mode => (/\.img$/i.test(name) ? "Disk" : "CDROM");
const errorText = (resp: { error: { data?: unknown; message: string } }) =>
  typeof resp.error.data === "string" ? resp.error.data : resp.error.message;

// Splits \\server\share\folder\image.iso (or smb://server/share/...) into its parts.
function parseLocation(location: string) {
  const [server = "", share = "", ...path] = location
    .trim()
    .replace(/^smb:/i, "")
    .replaceAll("/", "\\")
    .replace(/^\\+/, "")
    .split("\\");
  // Empty parts, from a trailing or doubled \, are dropped.
  return { server, share, path: path.filter(Boolean).join("\\") };
}

// DOMAIN\user names the domain; a bare user is an account on the server itself.
function parseUser(value: string) {
  const i = value.indexOf("\\");
  return i < 0
    ? { domain: "", username: value }
    : { domain: value.slice(0, i), username: value.slice(i + 1) };
}

const formatLocation = ({ server, share, path }: NetworkMediaSettings) =>
  server ? `\\\\${server}\\${share}\\${path}` : "";
const formatUser = ({ domain, username }: NetworkMediaSettings) =>
  domain ? `${domain}\\${username}` : username;

export function NetworkMediaSection({
  disabled,
  loading,
  error,
  onEdit,
  onMount,
}: {
  disabled: boolean;
  loading: boolean;
  error: string | null;
  onEdit: () => void;
  onMount: (params: { settings: NetworkMediaSettings; mode: Mode }, onMounted: () => void) => void;
}) {
  const { send } = useJsonRpc();
  const channel = useRTCStore(state => state.rpcDataChannel);
  const [settings, setSettings] = useState<NetworkMediaSettings>(EMPTY);
  const [location, setLocation] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [browser, setBrowser] = useState<{ folder: string; entries: NetworkMediaEntry[] } | null>(
    null,
  );
  const [browseError, setBrowseError] = useState<string | null>(null);
  const [saveLogin, setSaveLogin] = useState(false);
  const [saved, setSaved] = useState<NetworkMediaSettings[]>([]);
  const [deleting, setDeleting] = useState<string | null>(null);
  const [confirmDeleteAll, setConfirmDeleteAll] = useState(false);
  const edited = useRef(false);
  const browseRequest = useRef(0);

  useEffect(() => {
    send("getNetworkMediaSettings", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp || !Array.isArray(resp.result)) return;
      const list = resp.result as NetworkMediaSettings[];
      setSaved(list);
      if (edited.current || !list.length) return; // a reconnect must not overwrite what was typed
      setSettings(list[0]); // the newest saved image
      setLocation(formatLocation(list[0]));
      setSaveLogin(true);
    });
  }, [send, channel]);

  function update(change: Partial<NetworkMediaSettings>) {
    edited.current = true;
    browseRequest.current++; // a listing still on its way is for the old settings
    onEdit();
    setSettings(prev => {
      const next = { ...prev, ...change };
      // The saved password is only used for the server and login it was saved for.
      const sameLogin = (["server", "username", "domain"] as const).every(
        key => next[key] === prev[key],
      );
      if (!sameLogin && !change.password && prev.password === PASSWORD_MASK) next.password = "";
      return next;
    });
  }

  // Fills the form with a saved image; its password stays on the device.
  function applySaved(entry: NetworkMediaSettings) {
    setLocation(formatLocation(entry));
    setBrowser(null);
    setBrowseError(null);
    setSaveLogin(true);
    update(entry);
  }

  // Deletes a saved image and its login, or all of them without a location;
  // no password is needed, so a login that no longer works can go too.
  function deleteSaved(location = "") {
    send("deleteNetworkMediaSettings", { location }, (resp: JsonRpcResponse) => {
      setDeleting(null);
      setConfirmDeleteAll(false);
      if ("error" in resp) {
        notifications.error(m.mount_network_save_failed({ error: errorText(resp) }));
        return;
      }
      setSaved(list => list.filter(s => location && formatLocation(s) !== location));
      setSaveLogin(false);
    });
  }

  // The picker lists one folder of the share at a time.
  function openFolder(folder: string) {
    const request = ++browseRequest.current;
    send(
      "listNetworkMediaFolder",
      { settings: { ...settings, path: folder } },
      (resp: JsonRpcResponse) => {
        if (request !== browseRequest.current) return;
        if ("error" in resp) {
          setBrowseError(errorText(resp));
          return;
        }
        setBrowseError(null);
        setBrowser({ folder, entries: resp.result as NetworkMediaEntry[] });
      },
    );
  }

  function pick(entry: NetworkMediaEntry) {
    const path = browser?.folder ? `${browser.folder}\\${entry.name}` : entry.name;
    if (entry.folder) return openFolder(path);
    setLocation(formatLocation({ ...settings, path }));
    setBrowser(null);
    update({ path });
  }

  // Save the image and login only once they have worked.
  const mountAs = (mode: Mode) =>
    onMount({ settings, mode }, () => {
      if (!saveLogin) return;
      send("setNetworkMediaSettings", { settings }, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          notifications.error(m.mount_network_save_failed({ error: errorText(resp) }));
        }
      });
    });

  const ready = [settings.server, settings.share, settings.path].every(v => v.trim());
  const mode = modeOf(settings.path);
  const other: Mode = mode === "Disk" ? "CDROM" : "Disk";

  return (
    <section className="space-y-2">
      <h3 className={rowTitle}>{m.mount_network_title()}</h3>

      {saved.length > 0 && (
        <ul
          aria-label={m.mount_network_recent_label()}
          className="max-h-[148px] divide-y divide-line overflow-y-auto rounded-xl bg-surface"
        >
          {saved.map(entry => {
            const key = formatLocation(entry);
            return (
              <li key={key} className="group flex items-center justify-between gap-x-3 pr-3.5">
                <button
                  type="button"
                  className={`${listRow} min-w-0 flex-1`}
                  onClick={() => applySaved(entry)}
                >
                  <div className="min-w-0">
                    <div className={rowTitle} title={key}>
                      {key}
                    </div>
                    <div className={rowDetail}>{formatUser(entry) || "guest"}</div>
                  </div>
                </button>
                {deleting === key ? (
                  <div className="flex shrink-0 items-center gap-x-1.5">
                    <Button
                      size="XS"
                      theme="blank"
                      text={m.cancel()}
                      onClick={() => setDeleting(null)}
                    />
                    <Button
                      size="XS"
                      theme="danger"
                      text={m.delete()}
                      onClick={() => deleteSaved(key)}
                    />
                  </div>
                ) : (
                  <div className="shrink-0 opacity-0 transition-opacity duration-150 group-hover:opacity-100 focus-within:opacity-100 pointer-coarse:opacity-100">
                    <Button
                      size="XS"
                      theme="blank"
                      aria-label={m.delete()}
                      LeadingIcon={TrashIcon}
                      onClick={() => setDeleting(key)}
                    />
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}

      <div className="flex items-start gap-x-2">
        <div className="min-w-0 flex-1">
          <InputField
            size="SM"
            aria-label={m.mount_network_path_label()}
            placeholder="\\nas.local\isos\ubuntu.iso"
            value={location}
            onChange={e => {
              setLocation(e.target.value);
              setBrowser(null);
              setBrowseError(null);
              update(parseLocation(e.target.value));
            }}
          />
        </div>
        <Button
          size="SM"
          theme="light"
          text={m.mount_network_browse()}
          disabled={!settings.server || !settings.share}
          onClick={() => openFolder(settings.path.replace(/\\?[^\\]*\.(iso|img)$/i, ""))}
        />
      </div>
      {browseError && <InlineError text={browseError} />}
      {browser && (
        <ul className="max-h-[200px] divide-y divide-line overflow-y-auto rounded-xl bg-surface">
          {browser.folder && (
            <li>
              <button
                type="button"
                className={listRow}
                onClick={() => openFolder(browser.folder.replace(/\\?[^\\]*$/, ""))}
              >
                <FolderOpenIcon className="size-4 shrink-0 text-ink-subtle" />
                <span className={rowTitle}>..</span>
              </button>
            </li>
          )}
          {browser.entries.map(entry => (
            <li key={entry.name}>
              <button type="button" className={listRow} onClick={() => pick(entry)}>
                {entry.folder && <FolderIcon className="size-4 shrink-0 text-ink-subtle" />}
                <span className={`${rowTitle} flex-1`}>{entry.name}</span>
                {!entry.folder && <span className={rowDetail}>{formatters.bytes(entry.size)}</span>}
              </button>
            </li>
          ))}
          {browser.entries.length === 0 && (
            <li className="px-3.5 py-4 text-center text-[13px] leading-5 text-ink-muted">
              {m.mount_network_browse_empty()}
            </li>
          )}
        </ul>
      )}

      <div className="grid gap-2 sm:grid-cols-2">
        <InputField
          size="SM"
          aria-label={m.mount_network_username_label()}
          placeholder={m.mount_network_username_label()}
          autoComplete="off"
          value={formatUser(settings)}
          onChange={e => update(parseUser(e.target.value))}
        />
        <InputField
          size="SM"
          type={showPassword ? "text" : "password"}
          aria-label={m.mount_network_password_label()}
          placeholder={m.mount_network_password_label()}
          autoComplete="new-password"
          value={settings.password}
          onFocus={e => e.target.select()}
          onChange={e => update({ password: e.target.value })}
          TrailingElm={
            <button
              type="button"
              className="pointer-events-auto text-ink-subtle hover:text-ink"
              aria-label={m.mount_network_password_label()}
              aria-pressed={showPassword}
              onClick={() => setShowPassword(!showPassword)}
            >
              {showPassword ? <EyeIcon className="size-4" /> : <EyeSlashIcon className="size-4" />}
            </button>
          }
        />
      </div>

      <Select
        size="SM"
        fullWidth
        aria-label={m.mount_network_protocol_label()}
        value={settings.protocol}
        onChange={value => update({ protocol: value as NetworkMediaSettings["protocol"] })}
        options={[
          { label: m.mount_network_protocol_auto(), value: "auto" },
          { label: "SMB 3", value: "smb3" },
          { label: "SMB 2", value: "smb2" },
        ]}
      />

      <div className="flex items-center justify-between gap-x-3">
        <CheckboxWithLabel
          label={m.mount_network_save_login()}
          checked={saveLogin}
          onChange={e => setSaveLogin(e.target.checked)}
        />
        <SplitButtonGroup>
          <SplitButtonPrimary
            size="SM"
            label={m.mount_button_mount()}
            loading={loading}
            disabled={!ready || disabled}
            onClick={() => mountAs(mode)}
          />
          <SplitButtonCaret
            size="SM"
            disabled={!ready || disabled}
            menuItems={[
              { label: m.mount_as({ mode: modeLabel(other) }), onClick: () => mountAs(other) },
            ]}
          />
        </SplitButtonGroup>
      </div>

      {saved.length > 0 && (
        <Button
          size="XS"
          theme="blank"
          LeadingIcon={TrashIcon}
          text={m.mount_network_forget_all()}
          onClick={() => setConfirmDeleteAll(true)}
        />
      )}
      <ConfirmDialog
        open={confirmDeleteAll}
        onClose={() => setConfirmDeleteAll(false)}
        variant="danger"
        title={m.mount_network_forget_all()}
        description={m.mount_network_forget_all_confirm()}
        confirmText={m.delete()}
        onConfirm={() => deleteSaved()}
      />
      {error && <InlineError text={error} />}
    </section>
  );
}
