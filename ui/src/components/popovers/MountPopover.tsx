import { TrashIcon } from "@phosphor-icons/react/Trash";
import { UploadSimpleIcon } from "@phosphor-icons/react/UploadSimple";
import { GlobalIcon } from "@solar-icons/react/linear/global";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { cx } from "@/cva.config";
import { isOnDevice } from "@/main";
import notifications from "@/notifications";
import { formatters } from "@/utils";
import { remainingTime } from "@/utils/uploadEta";
import { Button } from "@components/Button";
import { Panel } from "@components/Card";
import { Combobox, type ComboboxOption } from "@components/Combobox";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { SiArchlinux, SiDebian, SiFedora, SiOpensuse, SiUbuntu } from "@components/Icons";
import { InlineError } from "@components/InlineError";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SplitButtonCaret, SplitButtonGroup, SplitButtonPrimary } from "@components/SplitButton";
import {
  RemoteVirtualMediaState,
  useCapability,
  useMountMediaStore,
  useRTCStore,
} from "@hooks/stores";
import { JsonRpcRequest, JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { useStorageUpload } from "@hooks/useStorageUpload";
import { useVideoStreamPause } from "@hooks/useVideoStreamPause";
import { m } from "@localizations/messages.js";

import { NetworkMediaSection } from "./NetworkMediaSection";

type Mode = RemoteVirtualMediaState["mode"];

interface StorageFile {
  name: string;
  size: number;
  createdAt: Date;
}

interface StorageSpace {
  bytesUsed: number;
  bytesFree: number;
}

interface StorageState {
  initialized: boolean;
  cardPresent: boolean;
  filesystemMounted: boolean;
}

interface StorageDownload {
  status: "idle" | "downloading" | "done" | "failed" | "cancelled";
  filename?: string;
  size: number;
  received: number;
  error?: string;
}

const popularImages: ComboboxOption[] = [
  {
    icon: <SiUbuntu className="text-[#E95420]" />,
    label: "Ubuntu 24.04 LTS",
    value: "https://releases.ubuntu.com/24.04.4/ubuntu-24.04.4-desktop-amd64.iso",
  },
  {
    icon: <SiDebian className="text-[#D70A53]" />,
    label: "Debian 13 Trixie Netinst",
    value:
      "https://cdimage.debian.org/debian-cd/current/amd64/iso-cd/debian-13.5.0-amd64-netinst.iso",
  },
  {
    icon: <SiDebian className="text-[#D70A53]" />,
    label: "Debian 12 Bookworm (old-stable)",
    value:
      "https://cdimage.debian.org/mirror/cdimage/archive/12.11.0/amd64/iso-cd/debian-12.11.0-amd64-netinst.iso",
  },
  {
    icon: <SiFedora className="text-[#51A2DA]" />,
    label: "Fedora 42",
    value:
      "https://download.fedoraproject.org/pub/fedora/linux/releases/42/Workstation/x86_64/iso/Fedora-Workstation-Live-42-1.1.x86_64.iso",
  },
  {
    icon: <SiOpensuse className="text-[#73BA25]" />,
    label: "openSUSE Leap 16.1",
    value:
      "https://download.opensuse.org/distribution/leap/16.1/offline/Leap-16.1-online-installer-x86_64.install.iso",
  },
  {
    icon: <SiOpensuse className="text-[#73BA25]" />,
    label: "openSUSE Tumbleweed",
    value:
      "https://download.opensuse.org/tumbleweed/iso/openSUSE-Tumbleweed-NET-x86_64-Current.iso",
  },
  {
    icon: <SiArchlinux className="text-[#1793D1]" />,
    label: "Arch Linux",
    value: "https://archlinux.doridian.net/iso/latest/archlinux-x86_64.iso",
  },
  {
    icon: <GlobalIcon className="text-ink-subtle" />,
    label: "netboot.xyz",
    value: "https://boot.netboot.xyz/ipxe/netboot.xyz-legacy.iso",
  },
];

const INCOMPLETE = ".incomplete";
const modeLabel = (mode: Mode) => (mode === "Disk" ? m.mount_mode_disk() : m.mount_mode_cdrom());
const modeOf = (name: string): Mode => (/\.img$/i.test(name) ? "Disk" : "CDROM");
const errorText = (resp: { error: { data?: unknown; message: string } }) =>
  typeof resp.error.data === "string" ? resp.error.data : resp.error.message;

function parseStorageState(value: unknown): StorageState | null {
  if (typeof value !== "object" || value === null) return null;
  const { initialized, cardPresent, filesystemMounted } = value as Partial<StorageState>;
  if (
    typeof initialized !== "boolean" ||
    typeof cardPresent !== "boolean" ||
    typeof filesystemMounted !== "boolean"
  ) {
    return null;
  }
  return { initialized, cardPresent, filesystemMounted };
}

const isStorageReady = (state: StorageState | null) =>
  state?.initialized === true && state.cardPresent && state.filesystemMounted;

function parseHttpUrl(value: string): URL | null {
  try {
    const parsed = new URL(value.trim());
    return parsed.protocol === "http:" || parsed.protocol === "https:" ? parsed : null;
  } catch {
    return null;
  }
}

function fileNameFromUrl(url: URL | null): string {
  const last = url?.pathname.split("/").pop() ?? "";
  try {
    return decodeURIComponent(last);
  } catch {
    return last;
  }
}

const encoder = new TextEncoder();
const maxNameBytes = 255 - INCOMPLETE.length;
const isImageName = (name: string) =>
  /^[^./\\\p{Cc}][^/\\\p{Cc}]*\.(iso|img)$/iu.test(name) &&
  encoder.encode(name).length <= maxNameBytes;

function downloadFileName(name: string): string {
  if (isImageName(name)) return name;
  const base = Array.from(name.replace(/[/\\\p{Cc}]/gu, "").replace(/^\.+/, "")).slice(
    0,
    maxNameBytes,
  );
  while (encoder.encode(`${base.join("")}.iso`).length > maxNameBytes) base.pop();
  return `${base.join("") || "image"}.iso`;
}

const rowTitle = "truncate text-[13px] leading-5 font-medium text-ink";
const rowDetail = "truncate text-[12.5px] leading-5 text-ink-muted tabular-nums";

function timeLeft(seconds: number): string {
  const time = remainingTime(seconds);
  if (time.unit === "s") return m.mount_upload_time_left_seconds({ seconds: time.seconds });
  if (time.unit === "min") return m.mount_upload_time_left_minutes({ minutes: time.minutes });
  return m.mount_upload_time_left_hours({ hours: time.hours, minutes: time.minutes });
}

function Transfer({
  label,
  name,
  detail,
  percent,
  onCancel,
}: {
  label: string;
  name: string;
  detail: string;
  percent: number | null;
  onCancel: () => void;
}) {
  return (
    <li className="space-y-2 px-3.5 py-2.5">
      <div className="flex items-center justify-between gap-x-3">
        <div className="min-w-0">
          <div className={rowTitle}>{name}</div>
          <div className={rowDetail}>{detail}</div>
        </div>
        <Button size="XS" theme="light" text={m.cancel()} onClick={onCancel} />
      </div>
      <div
        role="progressbar"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent === null ? undefined : Math.round(percent)}
        className="h-1 overflow-hidden rounded-full bg-line-strong"
      >
        <div
          className={cx(
            "h-full rounded-full bg-accent transition-[width] duration-500 ease-linear",
            percent === null && "animate-pulse",
          )}
          style={{ width: `${percent ?? 100}%` }}
        />
      </div>
    </li>
  );
}

function CardStatus({
  state,
  failed,
  onFormatted,
}: {
  state: StorageState | null;
  failed: boolean;
  onFormatted: () => void;
}) {
  const { send } = useJsonRpc();
  const channel = useRTCStore(state => state.rpcDataChannel);
  const [confirming, setConfirming] = useState(false);
  const [formatting, setFormatting] = useState(false);
  useEffect(() => setFormatting(false), [channel]);
  const canFormat =
    !failed && state?.initialized === true && state.cardPresent && !state.filesystemMounted;
  const status =
    failed || (state !== null && !state.initialized)
      ? { label: m.mount_tf_card_service_unavailable(), color: "bg-red-500" }
      : state === null
        ? { label: m.mount_calculating(), color: "bg-line-strong" }
        : !state.cardPresent
          ? { label: m.mount_tf_card_not_detected(), color: "bg-amber-500" }
          : !state.filesystemMounted
            ? { label: m.mount_tf_card_filesystem_unavailable(), color: "bg-amber-500" }
            : { label: m.mount_tf_card_ready(), color: "bg-green-500" };

  const format = () => {
    setFormatting(true);
    send("formatStorage", {}, (resp: JsonRpcResponse) => {
      setFormatting(false);
      setConfirming(false);
      if ("error" in resp) {
        notifications.error(m.mount_tf_card_format_error({ error: errorText(resp) }));
        return;
      }
      notifications.success(m.mount_tf_card_format_success());
      onFormatted();
    }).then(sent => {
      if (!sent) setFormatting(false);
    });
  };

  return (
    <div className="flex items-center justify-between gap-x-3 px-3.5 py-2.5">
      <div className="min-w-0 flex-1">
        <div className={rowTitle}>{m.mount_tf_card()}</div>
        <div className="flex items-center gap-x-1.5">
          <span className={cx("size-1.5 shrink-0 rounded-full", status.color)} />
          <span className="text-[12.5px] leading-5 text-ink-muted">{status.label}</span>
        </div>
        <ConfirmDialog
          open={confirming}
          onClose={() => setConfirming(false)}
          variant="danger"
          title={m.mount_tf_card_format_title()}
          description={m.mount_tf_card_format_lead()}
          confirmText={m.mount_tf_card_format()}
          isConfirming={formatting}
          onConfirm={format}
        />
      </div>
      {canFormat && (
        <Button
          size="XS"
          theme="light"
          text={m.mount_tf_card_format()}
          onClick={() => setConfirming(true)}
        />
      )}
    </div>
  );
}

export default function MountPopover() {
  useVideoStreamPause();
  const { send } = useJsonRpc();
  const channel = useRTCStore(state => state.rpcDataChannel);
  const { remoteVirtualMediaState: mounted, setRemoteVirtualMediaState } = useMountMediaStore();
  const removableStorage = useCapability("removable_storage");
  const storageDownload = useCapability("storage_download");
  const uploadChannel = useCapability("upload_channel");
  const networkMedia = useCapability("network_media");

  const [files, setFiles] = useState<StorageFile[]>([]);
  const [space, setSpace] = useState<StorageSpace | null>(null);
  const [storageState, setStorageState] = useState<StorageState | null>(null);
  const [storageStateFailed, setStorageStateFailed] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<{
    at: "storage" | "url" | "network";
    message: string;
  } | null>(null);
  const [deleting, setDeleting] = useState<string | null>(null);
  const [url, setUrl] = useState("");
  const [download, setDownload] = useState<StorageDownload | null>(null);
  const [downloadSpeed, setDownloadSpeed] = useState<number | null>(null);
  const downloadSample = useRef<{ received: number; time: number } | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const resuming = useRef<string | null>(null);

  useEffect(() => setBusy(null), [channel]);

  const syncMounted = useCallback(
    (done?: () => void) => {
      send("getVirtualMediaState", {}, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          notifications.error(m.mount_get_state_error({ error: resp.error.message }));
        } else {
          setRemoteVirtualMediaState(resp.result as RemoteVirtualMediaState | null);
        }
        done?.();
      }).then(sent => {
        if (!sent) done?.();
      });
    },
    [send, setRemoteVirtualMediaState],
  );

  const loadFiles = useCallback(() => {
    send("listStorageFiles", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(m.mount_error_list_storage({ error: errorText(resp) }));
        return;
      }
      const result = resp.result as {
        files: { filename: string; size: number; createdAt: string }[];
      };
      setFiles(
        result.files.map(file => ({
          name: file.filename,
          size: file.size,
          createdAt: new Date(file.createdAt),
        })),
      );
    });
    send("getStorageSpace", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(m.mount_error_get_storage_space({ error: errorText(resp) }));
        return;
      }
      setSpace(resp.result as StorageSpace);
    });
  }, [send]);

  const syncStorage = useCallback(() => {
    if (!removableStorage) {
      loadFiles();
      return;
    }
    setStorageStateFailed(false);
    send("getStorageState", {}, (resp: JsonRpcResponse) => {
      const state = "error" in resp ? null : parseStorageState(resp.result);
      setStorageState(state);
      setStorageStateFailed(state === null);
      if (isStorageReady(state)) {
        loadFiles();
        return;
      }
      setFiles([]);
      setSpace(null);
      setDeleting(null);
    });
  }, [loadFiles, removableStorage, send]);

  useEffect(() => {
    syncMounted();
    syncStorage();
  }, [syncMounted, syncStorage]);

  const storageStateJson = JSON.stringify(storageState);
  useEffect(() => {
    if (!removableStorage) return;
    const timer = setInterval(() => {
      send("getStorageState", {}, (resp: JsonRpcResponse) => {
        const state = "error" in resp ? null : parseStorageState(resp.result);
        if (JSON.stringify(state) !== storageStateJson) syncStorage();
      });
    }, 3000);
    return () => clearInterval(timer);
  }, [removableStorage, send, storageStateJson, syncStorage]);

  const uploader = useStorageUpload(syncStorage);

  const applyDownload = useCallback(
    (next: StorageDownload) => {
      const now = Date.now();
      const last = downloadSample.current;
      if (next.status !== "downloading") {
        downloadSample.current = null;
        setDownloadSpeed(null);
      } else if (!last) {
        downloadSample.current = { received: next.received, time: now };
      } else if (now - last.time >= 400) {
        const current = ((next.received - last.received) * 1000) / (now - last.time);
        setDownloadSpeed(previous =>
          previous === null ? current : previous * 0.7 + current * 0.3,
        );
        downloadSample.current = { received: next.received, time: now };
      }
      setDownload(next.status === "downloading" ? next : null);
      if (next.status === "done") syncStorage();
      if (next.status === "failed" && next.error) {
        setError({ at: "url", message: m.mount_download_error({ error: next.error }) });
      }
    },
    [syncStorage],
  );

  const { send: sendWithEvents } = useJsonRpc(
    useCallback(
      (payload: JsonRpcRequest) => {
        if (payload.method === "storageDownloadState") {
          applyDownload(payload.params as StorageDownload);
        }
      },
      [applyDownload],
    ),
  );

  useEffect(() => {
    if (!storageDownload) return;
    sendWithEvents("getStorageDownloadState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      const state = resp.result as StorageDownload;
      if (state.status === "downloading") applyDownload(state);
    });
  }, [applyDownload, sendWithEvents, storageDownload]);

  const mount = (
    at: "storage" | "url" | "network",
    key: string,
    method: string,
    params: object,
    onMounted?: () => void,
  ) => {
    setError(null);
    setBusy(key);
    send(method, params, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        setBusy(null);
        setError({ at, message: errorText(resp) });
        return;
      }
      onMounted?.();
      syncMounted(() => setBusy(null));
    }).then(sent => {
      if (!sent) setBusy(null);
    });
  };

  const unmount = () => {
    setBusy("unmount");
    send("unmountImage", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        setBusy(null);
        notifications.error(m.mount_unmount_error({ error: resp.error.message }));
        return;
      }
      syncMounted(() => setBusy(null));
      syncStorage();
    }).then(sent => {
      if (!sent) setBusy(null);
    });
  };

  const deleteFile = (name: string) => {
    send("deleteStorageFile", { filename: name }, (resp: JsonRpcResponse) => {
      setDeleting(null);
      if ("error" in resp) {
        notifications.error(m.mount_error_delete_file({ error: errorText(resp) }));
        return;
      }
      syncStorage();
    });
  };

  const pickFile = (resume?: string) => {
    if (!isOnDevice && !uploadChannel) {
      notifications.error(m.mount_upload_local_network_only());
      return;
    }
    resuming.current = resume ?? null;
    fileInput.current?.click();
  };

  const onFilePicked = (event: React.ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    const expected = resuming.current?.slice(0, -INCOMPLETE.length);
    if (expected && file.name !== expected) {
      uploader.setError(m.mount_please_select_file({ name: expected }));
      return;
    }
    setError(null);
    setDeleting(current => (current === file.name + INCOMPLETE ? null : current));
    uploader.start(file);
  };

  const parsedUrl = useMemo(() => parseHttpUrl(url), [url]);
  const urlFileName = fileNameFromUrl(parsedUrl);
  const suggestions = useMemo(() => {
    const query = url.trim().toLowerCase();
    return popularImages.filter(image => image.label.toLowerCase().includes(query));
  }, [url]);

  const startDownload = () => {
    setError(null);
    setBusy("download");
    sendWithEvents(
      "startStorageDownload",
      { url: url.trim(), filename: downloadFileName(urlFileName) },
      (resp: JsonRpcResponse) => {
        setBusy(null);
        if ("error" in resp) {
          setError({ at: "url", message: m.mount_download_error({ error: errorText(resp) }) });
          return;
        }
        setUrl("");
        applyDownload(resp.result as StorageDownload);
      },
    ).then(sent => {
      if (!sent) setBusy(null);
    });
  };

  const storageReady = !removableStorage || isStorageReady(storageState);
  const transferring = uploader.upload !== null || download !== null;
  const total = space ? space.bytesUsed + space.bytesFree : 0;
  const source =
    mounted?.source === "HTTP"
      ? m.mount_streaming_from_url()
      : mounted?.source === "Network"
        ? m.mount_streaming_from_network()
        : mounted?.source === "Storage"
          ? m.mount_mounted_from_storage()
          : m.mount_mounted_builtin_installer();

  return (
    <Panel>
      <div data-stagger className="space-y-4 p-4 py-3">
        <SettingsPageHeader
          title={m.mount_virtual_media()}
          description={m.mount_virtual_media_description()}
        />

        {mounted ? (
          <div
            className="flex items-center justify-between gap-x-3 rounded-xl bg-surface px-3.5 py-3"
            data-testid="mounted-media"
          >
            <div className="min-w-0">
              <div className={rowTitle}>{mounted.filename || mounted.url}</div>
              <div className={rowDetail}>
                {[modeLabel(mounted.mode), mounted.size && formatters.bytes(mounted.size), source]
                  .filter(Boolean)
                  .join(" · ")}
              </div>
            </div>
            <Button
              size="XS"
              theme="light"
              text={m.mount_unmount()}
              loading={busy === "unmount"}
              disabled={busy !== null}
              onClick={unmount}
            />
          </div>
        ) : (
          <>
            <section className="space-y-2">
              <div className="flex items-center justify-between gap-x-3">
                <h3 className={rowTitle}>{m.mount_images_title()}</h3>
                <Button
                  size="XS"
                  theme="blank"
                  text={m.mount_upload()}
                  LeadingIcon={UploadSimpleIcon}
                  disabled={!storageReady || uploader.upload !== null}
                  onClick={() => pickFile()}
                />
              </div>
              <input
                ref={fileInput}
                type="file"
                accept=".iso, .img"
                className="hidden"
                onChange={onFilePicked}
              />
              <div className="divide-y divide-line rounded-xl bg-surface">
                {removableStorage && (
                  <CardStatus
                    state={storageState}
                    failed={storageStateFailed}
                    onFormatted={syncStorage}
                  />
                )}
                {storageReady && (
                  <ul className="max-h-[236px] divide-y divide-line overflow-y-auto">
                    {uploader.upload && (
                      <Transfer
                        label={m.mount_uploading()}
                        name={uploader.upload.name}
                        percent={uploader.upload.percent}
                        detail={[
                          `${Math.round(uploader.upload.percent)}%`,
                          uploader.upload.speed !== null &&
                            `${formatters.bytes(uploader.upload.speed, 1)}/s`,
                          uploader.upload.secondsLeft !== null &&
                            timeLeft(uploader.upload.secondsLeft),
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                        onCancel={uploader.cancel}
                      />
                    )}
                    {download && (
                      <Transfer
                        label={m.mount_downloading()}
                        name={download.filename ?? ""}
                        percent={
                          download.size > 0
                            ? Math.min((download.received / download.size) * 100, 100)
                            : null
                        }
                        detail={[
                          download.size > 0
                            ? `${formatters.bytes(download.received)} / ${formatters.bytes(download.size)}`
                            : formatters.bytes(download.received),
                          downloadSpeed !== null && `${formatters.bytes(downloadSpeed, 1)}/s`,
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                        onCancel={() => sendWithEvents("cancelStorageDownload", {})}
                      />
                    )}
                    {files.map(file => {
                      const incomplete = file.name.endsWith(INCOMPLETE);
                      const uploading =
                        uploader.upload !== null && file.name === uploader.upload.name + INCOMPLETE;
                      const mode = modeOf(file.name);
                      const other: Mode = mode === "Disk" ? "CDROM" : "Disk";
                      const mountAs = (as: Mode) =>
                        mount("storage", file.name, "mountWithStorage", {
                          filename: file.name,
                          mode: as,
                        });
                      return (
                        <li
                          key={file.name}
                          className="group flex items-center justify-between gap-x-3 px-3.5 py-2.5"
                        >
                          <div className="min-w-0">
                            <div className={rowTitle} title={file.name}>
                              {file.name}
                            </div>
                            <div className={rowDetail}>
                              {formatters.bytes(file.size)} ·{" "}
                              {formatters.date(file.createdAt, { month: "short" })}
                            </div>
                          </div>
                          {deleting === file.name ? (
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
                                onClick={() => deleteFile(file.name)}
                              />
                            </div>
                          ) : (
                            <div className="flex shrink-0 items-center gap-x-1.5">
                              <div className="opacity-0 transition-opacity duration-150 group-hover:opacity-100 focus-within:opacity-100 pointer-coarse:opacity-100">
                                <Button
                                  size="XS"
                                  theme="blank"
                                  aria-label={m.delete()}
                                  LeadingIcon={TrashIcon}
                                  disabled={uploading}
                                  onClick={() => setDeleting(file.name)}
                                />
                              </div>
                              {incomplete ? (
                                <Button
                                  size="XS"
                                  theme="light"
                                  text={m.mount_resume_upload()}
                                  disabled={uploader.upload !== null}
                                  onClick={() => pickFile(file.name)}
                                />
                              ) : (
                                <SplitButtonGroup>
                                  <SplitButtonPrimary
                                    label={m.mount_button_mount()}
                                    loading={busy === file.name}
                                    disabled={busy !== null || transferring}
                                    onClick={() => mountAs(mode)}
                                  />
                                  <SplitButtonCaret
                                    disabled={busy !== null || transferring}
                                    menuItems={[
                                      {
                                        label: m.mount_as({ mode: modeLabel(other) }),
                                        onClick: () => mountAs(other),
                                      },
                                    ]}
                                  />
                                </SplitButtonGroup>
                              )}
                            </div>
                          )}
                        </li>
                      );
                    })}
                    {files.length === 0 && !uploader.upload && !download && (
                      <li className="px-3.5 py-6 text-center text-[13px] leading-5 text-ink-muted">
                        {m.mount_no_images()}
                      </li>
                    )}
                  </ul>
                )}
                {space && total > 0 && (
                  <div className="flex items-center gap-x-3 px-3.5 py-2.5 text-xs text-ink-subtle tabular-nums">
                    <span>
                      {m.mount_bytes_used({ bytesUsed: formatters.bytes(space.bytesUsed, 1) })}
                    </span>
                    <div className="h-1 flex-1 overflow-hidden rounded-full bg-line-strong">
                      <div
                        className="h-full rounded-full bg-ink-faint"
                        style={{ width: `${(space.bytesUsed / total) * 100}%` }}
                      />
                    </div>
                    <span>
                      {m.mount_bytes_free({ bytesFree: formatters.bytes(space.bytesFree, 1) })}
                    </span>
                  </div>
                )}
              </div>
              {uploader.error && (
                <InlineError text={m.mount_upload_error({ error: uploader.error })} />
              )}
              {error?.at === "storage" && <InlineError text={error.message} />}
            </section>

            <section className="space-y-2">
              <h3 className={rowTitle}>{m.mount_url_input_label()}</h3>
              <div className="flex items-start gap-x-2">
                <div className="relative min-w-0 flex-1">
                  <Combobox
                    size="SM"
                    immediate
                    value={url ? { value: url, label: url } : null}
                    displayValue={() => url}
                    onInputChange={setUrl}
                    onChange={option => setUrl((option as ComboboxOption | null)?.value ?? "")}
                    options={() => suggestions}
                    placeholder={m.mount_url_placeholder()}
                    emptyMessage={null}
                  />
                </div>
                <SplitButtonGroup>
                  <SplitButtonPrimary
                    size="SM"
                    label={m.mount_button_mount()}
                    loading={busy === "url"}
                    disabled={!parsedUrl || busy !== null || transferring}
                    onClick={() =>
                      mount("url", "url", "mountWithHTTP", {
                        url: url.trim(),
                        mode: modeOf(urlFileName),
                      })
                    }
                  />
                  <SplitButtonCaret
                    size="SM"
                    disabled={!parsedUrl || busy !== null}
                    menuItems={[
                      ...(["CDROM", "Disk"] as const).map(as => ({
                        label: m.mount_as({ mode: modeLabel(as) }),
                        disabled: transferring,
                        onClick: () =>
                          mount("url", "url", "mountWithHTTP", { url: url.trim(), mode: as }),
                      })),
                      ...(storageDownload
                        ? [
                            {
                              label: m.mount_download_to_storage(),
                              disabled: !storageReady || download !== null,
                              onClick: startDownload,
                            },
                          ]
                        : []),
                    ]}
                  />
                </SplitButtonGroup>
              </div>
              {error?.at === "url" && <InlineError text={error.message} />}
            </section>

            {networkMedia && (
              <NetworkMediaSection
                disabled={busy !== null || transferring}
                loading={busy === "network"}
                error={error?.at === "network" ? error.message : null}
                onEdit={() => setError(current => (current?.at === "network" ? null : current))}
                onMount={(params, onMounted) =>
                  mount("network", "network", "mountWithNetwork", params, onMounted)
                }
              />
            )}
          </>
        )}
      </div>
    </Panel>
  );
}
