import { type ReactNode, useMemo } from "react";

import { useConnectionStatsStore } from "@/connection/store";
import { cx } from "@/cva.config";
import { downKeyNames, keys } from "@/keyboardMappings";
import { Button } from "@components/Button";
import {
  useCapability,
  useHidStore,
  useMouseMode,
  useMouseStore,
  useRTCStore,
  useSettingsStore,
  useVideoStore,
  type USBStates,
  VideoState,
} from "@hooks/stores";
import { useHidRpc } from "@hooks/useHidRpc";
import useKeyboard from "@hooks/useKeyboard";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { m } from "@localizations/messages.js";

function Dot({ on }: { on: boolean }) {
  return (
    <span
      aria-hidden
      className={cx("size-1.5 shrink-0 rounded-full", on ? "bg-accent" : "bg-line-strong")}
    />
  );
}

const OnDot = () => <Dot on />;
const OffDot = () => <Dot on={false} />;

function Stat({ label, wide, children }: { label: string; wide?: boolean; children: ReactNode }) {
  return (
    <div className="flex items-baseline gap-x-1.5 whitespace-nowrap">
      <span className="text-ink-subtle">{label}</span>
      <span className={cx("text-ink tabular-nums", wide && "min-w-20")}>{children}</span>
    </div>
  );
}

type Tone = "ok" | "idle" | "error";

const tones: Record<Tone, string> = {
  ok: "bg-green-500",
  idle: "bg-ink-faint",
  error: "bg-red-500",
};

function deviceStatus(state: RTCPeerConnectionState | null): { status: string; tone: Tone } | null {
  switch (state) {
    case "connected":
      return { status: m.peer_connection_connected(), tone: "ok" };
    case "connecting":
      return { status: m.peer_connection_connecting(), tone: "idle" };
    case "disconnected":
      return { status: m.peer_connection_disconnected(), tone: "idle" };
    case "failed":
      return { status: m.peer_connection_failed(), tone: "error" };
    case "closed":
      return { status: m.peer_connection_closed(), tone: "idle" };
    case "new":
      return { status: m.peer_connection_new(), tone: "idle" };
    default:
      return null;
  }
}

function usbStatus(state: USBStates, connected: boolean): { status: string; tone: Tone } | null {
  switch (connected ? state : "not attached") {
    case "configured":
      return { status: m.usb_state_connected(), tone: "ok" };
    case "attached":
    case "addressed":
      return { status: m.usb_state_connecting(), tone: "idle" };
    case "not attached":
      return { status: m.usb_state_disconnected(), tone: "idle" };
    case "suspended":
      return { status: m.usb_state_low_power_mode(), tone: "ok" };
    default:
      return null;
  }
}

function Status({ label, status, tone }: { label: string; status?: string; tone: Tone }) {
  return (
    <div className="flex items-center gap-x-1.5 whitespace-nowrap">
      <span
        aria-hidden
        className={cx("size-1.5 shrink-0 rounded-full transition-colors", tones[tone])}
      />
      <span className="font-medium text-ink">{label}</span>
      {status && <span>{status}</span>}
    </div>
  );
}

function Light({ on, label }: { on: boolean; label: string }) {
  return (
    <div
      className={cx(
        "flex h-7 shrink-0 items-center gap-x-1.5 px-2.5 font-display font-medium",
        on ? "text-ink" : "text-ink-subtle",
      )}
    >
      <Dot on={on} />
      {label}
    </div>
  );
}

function MouseStat() {
  const { mouseX, mouseY, mouseMove } = useMouseStore();
  const mouseMode = useMouseMode();
  return mouseMode === "absolute" ? (
    <Stat label={m.info_pointer()} wide>
      {mouseX},{mouseY}
    </Stat>
  ) : (
    <Stat label={m.info_last_move()} wide>
      {mouseMove
        ? `${mouseMove.x},${mouseMove.y} ${mouseMove.buttons ? `(${mouseMove.buttons})` : ""}`
        : "N/A"}
    </Stat>
  );
}

export default function InfoBar({ deviceName }: { deviceName?: string | null }) {
  const isPasteInProgress = useHidStore(state => state.isPasteInProgress);
  const keyboardLedState = useHidStore(state => state.keyboardLedState);
  const usbState = useHidStore(state => state.usbState);
  const { rpcHidStatus, rpcHidReady } = useHidRpc();
  const { handleKeyPress } = useKeyboard();
  const isPhone = usePhoneLayout();

  const videoClientSize = useVideoStore(
    (state: VideoState) => `${Math.round(state.clientWidth)}x${Math.round(state.clientHeight)}`,
  );

  const videoSize = useVideoStore(
    (state: VideoState) => `${Math.round(state.width)}x${Math.round(state.height)}`,
  );

  const { debugMode, showPressedKeys } = useSettingsStore();
  const isTurnServerInUse = useConnectionStatsStore(state => state.last?.relayed ?? false);
  const videoCodec = useConnectionStatsStore(state => state.last?.codec ?? null);
  const videoKbps = useConnectionStatsStore(state => state.points.at(-1)?.kbps ?? null);
  const videoBitrate = videoKbps === null ? null : `${Math.round(videoKbps)} kbps`;
  const { hdmiState, osServices } = useVideoStore();
  const hasOsServices = useCapability("os_services");

  const peerConnectionState = useRTCStore(state => state.peerConnectionState);
  const device = deviceStatus(peerConnectionState);
  const usb = usbStatus(usbState, peerConnectionState === "connected");

  const keyboardAvailable = usbState === "configured" && rpcHidReady;

  const toggleLock = (key: number) => {
    if (!keyboardAvailable) return;
    void handleKeyPress(key, true);
    setTimeout(() => void handleKeyPress(key, false), 100);
  };

  const keysDownState = useHidStore(state => (showPressedKeys ? state.keysDownState : null));
  const displayKeys = useMemo(
    () => (keysDownState ? downKeyNames(keysDownState).join(", ") : ""),
    [keysDownState],
  );

  const stats = (
    <>
      {debugMode && (
        <>
          <Stat label={m.info_resolution()}>{videoSize}</Stat>
          <Stat label={m.info_video_size()}>{videoClientSize}</Stat>
          <MouseStat />
          <Stat label={m.info_usb_state()}>{usbState}</Stat>
          <Stat label={m.info_hdmi_state()}>{hdmiState}</Stat>
          {videoCodec && <Stat label={m.info_codec()}>{videoCodec}</Stat>}
          {videoBitrate && <Stat label={m.info_bitrate()}>{videoBitrate}</Stat>}
          <Stat label={m.info_hidrpc_state()}>{rpcHidStatus}</Stat>
        </>
      )}
      {isPasteInProgress && <Stat label={m.info_paste_mode()}>{m.info_paste_enabled()}</Stat>}
      {displayKeys && <Stat label={m.info_keys()}>{displayKeys}</Stat>}
    </>
  );
  const relayed = isTurnServerInUse && (
    <div className="shrink-0 whitespace-nowrap">{m.info_relayed_by_cloudflare()}</div>
  );
  const showOsServices = hasOsServices && osServices.enabled;
  const bar =
    "flex min-h-8 flex-wrap items-center justify-between gap-x-4 border-t border-line bg-column text-xs leading-5 text-ink-muted";
  const deviceLabel = deviceName || m.jetkvm_device();

  const locks = (
    <>
      <LockToggle
        label={m.info_caps_lock()}
        active={keyboardLedState.caps_lock}
        disabled={!keyboardAvailable}
        onToggle={() => toggleLock(keys.CapsLock)}
      />
      <LockToggle
        label={m.info_num_lock()}
        active={keyboardLedState.num_lock}
        disabled={!keyboardAvailable}
        onToggle={() => toggleLock(keys.NumLock)}
      />
      <LockToggle
        label={m.info_scroll_lock()}
        active={keyboardLedState.scroll_lock}
        disabled={!keyboardAvailable}
        onToggle={() => toggleLock(keys.ScrollLock)}
      />

      {keyboardLedState.compose && <Light on label={m.info_compose()} />}
      {keyboardLedState.kana && <Light on label={m.info_kana()} />}
      {keyboardLedState.shift && <Light on label={m.info_shift()} />}
    </>
  );

  if (isPhone) {
    const quiet = (state: { status: string; tone: Tone }) => ({
      tone: state.tone,
      status: state.tone === "ok" ? undefined : state.status,
    });
    const details = debugMode || isPasteInProgress || displayKeys || isTurnServerInUse;
    const deviceShown = device && quiet(device);
    const usbShown = usb && (usbState === "suspended" ? usb : quiet(usb));
    return (
      <div className={cx(bar, "pl-2")}>
        <div
          className={cx(
            "flex h-8 min-w-0 flex-wrap items-center gap-x-3 overflow-hidden *:h-8 *:shrink-0",
            deviceShown?.status || usbShown?.status ? "grow" : "flex-1",
          )}
        >
          <span aria-hidden className="-mr-3 w-0" />
          {deviceShown && <Status label="JetKVM" {...deviceShown} />}
          {usbShown && <Status label={m.usb()} {...usbShown} />}
          {showOsServices && (
            <Status label={m.info_os_services()} tone={osServices.connected ? "ok" : "idle"} />
          )}
        </div>
        <div className="ml-auto flex shrink-0 items-center">{locks}</div>
        {details && (
          <div className="flex basis-full flex-wrap items-center gap-x-4 pr-2 pb-1.5">
            {stats}
            {relayed}
          </div>
        )}
      </div>
    );
  }

  return (
    <div className={cx(bar, "px-1.5")}>
      <div className="flex flex-wrap items-center gap-x-4 px-1.5">
        {device && <Status label={deviceLabel} {...device} />}
        {usb && <Status label={m.usb()} {...usb} />}
        {stats}
      </div>

      <div className="ml-auto flex flex-wrap items-center">
        {relayed && <div className="px-2.5">{relayed}</div>}

        {showOsServices && (
          <>
            <Light on={osServices.connected} label={m.info_os_services()} />
            <Light on={osServices.video} label={m.info_guest_video()} />
            <Light on={osServices.clipboard} label={m.info_guest_clipboard()} />
          </>
        )}

        {locks}
      </div>
    </div>
  );
}

function LockToggle({
  label,
  active,
  disabled,
  onToggle,
}: {
  label: string;
  active: boolean;
  disabled: boolean;
  onToggle: () => void;
}) {
  return (
    <Button
      size="XS"
      theme="blank"
      aria-pressed={active}
      disabled={disabled}
      onMouseDown={e => e.preventDefault()}
      onClick={onToggle}
      LeadingIcon={active ? OnDot : OffDot}
      text={label}
    />
  );
}
