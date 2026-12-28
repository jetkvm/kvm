import { create } from "zustand";
import { createJSONStorage, persist } from "zustand/middleware";

import { MAX_STEPS_PER_MACRO, MAX_TOTAL_MACROS } from "@/constants/macros";
import type { TerminalTheme } from "@components/terminalThemes";

// Define the JsonRpc types for better type checking
interface JsonRpcResponse {
  jsonrpc: string;
  result?: unknown;
  error?: {
    code: number;
    message: string;
    data?: unknown;
  };
  id: number | string | null;
}

export type PostRebootAction = {
  healthCheck: string;
  redirectTo: string;
} | null;

// Constants and types
export type AvailableTerminalTypes = "kvm" | "serial" | "cdcacm" | "guest" | "none";

export interface User {
  sub: string;
  email?: string;
  picture?: string;
}

export interface UserState {
  user: User | null;
  setUser: (user: User | null) => void;
}

export interface UIState {
  connectionStatsOpen: boolean;
  setConnectionStatsOpen: (open: boolean) => void;

  disableVideoFocusTrap: boolean;
  setDisableVideoFocusTrap: (enabled: boolean) => void;

  isWakeOnLanModalVisible: boolean;
  setWakeOnLanModalVisibility: (enabled: boolean) => void;

  isAttachedVirtualKeyboardVisible: boolean;
  setAttachedVirtualKeyboardVisibility: (enabled: boolean) => void;

  terminalType: AvailableTerminalTypes;
  setTerminalType: (type: UIState["terminalType"]) => void;

  activeExtension: string;
  setActiveExtension: (id: string) => void;

  rebootState: { isRebooting: boolean; postRebootAction: PostRebootAction } | null;
  setRebootState: (
    state: { isRebooting: boolean; postRebootAction: PostRebootAction } | null,
  ) => void;

  isOcrMode: boolean;
  setOcrMode: (enabled: boolean) => void;

  // Text captured from the browser clipboard that the paste popover should
  // open with; consumed by the popover once shown.
  pendingPasteText: string | null;
  setPendingPasteText: (text: string | null) => void;

  usbSerialConsoleEnabled: boolean;
  setUsbSerialConsoleEnabled: (enabled: boolean) => void;
}

export const useUiStore = create<UIState>(set => ({
  terminalType: "none",
  setTerminalType: (type: UIState["terminalType"]) => set({ terminalType: type }),

  activeExtension: "",
  setActiveExtension: (id: string) => set({ activeExtension: id }),

  connectionStatsOpen: false,
  setConnectionStatsOpen: (open: boolean) => set({ connectionStatsOpen: open }),

  disableVideoFocusTrap: false,
  setDisableVideoFocusTrap: (enabled: boolean) => set({ disableVideoFocusTrap: enabled }),

  isWakeOnLanModalVisible: false,
  setWakeOnLanModalVisibility: (enabled: boolean) => set({ isWakeOnLanModalVisible: enabled }),

  isAttachedVirtualKeyboardVisible: true,
  setAttachedVirtualKeyboardVisibility: (enabled: boolean) =>
    set({ isAttachedVirtualKeyboardVisible: enabled }),

  rebootState: null,
  setRebootState: state => set({ rebootState: state }),

  isOcrMode: false,
  setOcrMode: (enabled: boolean) => set({ isOcrMode: enabled }),

  pendingPasteText: null,
  setPendingPasteText: (text: string | null) => set({ pendingPasteText: text }),

  usbSerialConsoleEnabled: false,
  setUsbSerialConsoleEnabled: (enabled: boolean) => set({ usbSerialConsoleEnabled: enabled }),
}));

export interface RTCState {
  peerConnection: RTCPeerConnection | null;
  setPeerConnection: (pc: RTCState["peerConnection"]) => void;

  setRpcDataChannel: (channel: RTCDataChannel | null) => void;
  rpcDataChannel: RTCDataChannel | null;

  rpcHidProtocolVersion: number | null;
  setRpcHidProtocolVersion: (version: number | null) => void;

  rpcHidChannel: RTCDataChannel | null;
  setRpcHidChannel: (channel: RTCDataChannel | null) => void;

  rpcHidUnreliableChannel: RTCDataChannel | null;
  setRpcHidUnreliableChannel: (channel: RTCDataChannel | null) => void;

  rpcHidUnreliableNonOrderedChannel: RTCDataChannel | null;
  setRpcHidUnreliableNonOrderedChannel: (channel: RTCDataChannel | null) => void;

  peerConnectionState: RTCPeerConnectionState | null;
  setPeerConnectionState: (state: RTCPeerConnectionState) => void;

  transceiver: RTCRtpTransceiver | null;
  setTransceiver: (transceiver: RTCRtpTransceiver) => void;

  mediaStream: MediaStream | null;
  setMediaStream: (stream: MediaStream | null) => void;
  // MediaStream.addTrack() does not fire `addtrack`, so consumers that
  // need to react to a track joining the canonical stream watch this bump.
  mediaStreamTrackVersion: number;
  bumpMediaStreamTrackVersion: () => void;

  terminalChannel: RTCDataChannel | null;
  setTerminalChannel: (channel: RTCDataChannel | null) => void;
}

export const useRTCStore = create<RTCState>(set => ({
  peerConnection: null,
  setPeerConnection: (pc: RTCState["peerConnection"]) => set({ peerConnection: pc }),

  rpcDataChannel: null,
  setRpcDataChannel: channel => set({ rpcDataChannel: channel }),

  rpcHidProtocolVersion: null,
  setRpcHidProtocolVersion: version => set({ rpcHidProtocolVersion: version }),

  rpcHidChannel: null,
  setRpcHidChannel: channel => set({ rpcHidChannel: channel }),

  rpcHidUnreliableChannel: null,
  setRpcHidUnreliableChannel: channel => set({ rpcHidUnreliableChannel: channel }),

  rpcHidUnreliableNonOrderedChannel: null,
  setRpcHidUnreliableNonOrderedChannel: channel =>
    set({ rpcHidUnreliableNonOrderedChannel: channel }),

  transceiver: null,
  setTransceiver: transceiver => set({ transceiver }),

  peerConnectionState: null,
  setPeerConnectionState: state => set({ peerConnectionState: state }),

  mediaStream: null,
  setMediaStream: stream => set({ mediaStream: stream, mediaStreamTrackVersion: 0 }),
  mediaStreamTrackVersion: 0,
  bumpMediaStreamTrackVersion: () =>
    set(s => ({ mediaStreamTrackVersion: s.mediaStreamTrackVersion + 1 })),

  terminalChannel: null,
  setTerminalChannel: channel => set({ terminalChannel: channel }),
}));

export interface MouseMove {
  x: number;
  y: number;
  buttons: number;
}

export type MouseMode = "absolute" | "relative";

export type PointerType = "mouse" | "pen" | "touch";

export type PointerArea = "video" | "picture";

export interface MouseState {
  mice: Record<MouseMode, boolean>;
  setMice: (mice: Record<MouseMode, boolean>) => void;
  /** Null on firmware without pointer types. */
  pointerType: PointerType | null;
  setPointerType: (type: PointerType | null) => void;
  mouseX: number;
  mouseY: number;
  mouseMove?: MouseMove;
  setMouseMove: (move?: MouseMove) => void;
  setMousePosition: (x: number, y: number) => void;
}

export const useMouseStore = create<MouseState>(set => ({
  mice: { absolute: true, relative: true },
  setMice: mice => set({ mice }),
  pointerType: null,
  setPointerType: pointerType => set({ pointerType }),
  mouseX: 0,
  mouseY: 0,
  setMouseMove: move => set({ mouseMove: move }),
  setMousePosition: (x, y) => set({ mouseX: x, mouseY: y }),
}));

export type HdmiStates = "ready" | "no_signal" | "no_lock" | "out_of_range" | "connecting";
export type HdmiErrorStates = Extract<
  VideoState["hdmiState"],
  "no_signal" | "no_lock" | "out_of_range"
>;

export interface HdmiState {
  ready: boolean;
  error?: HdmiErrorStates;
}

export type VideoSource = "physical" | "guest" | "switching_to_physical" | "switching_to_guest";

// Clipboard access advertised by a connected OS Services sender.
export interface GuestClipboardState {
  read: boolean;
  write: boolean;
  // A write also sets the primary selection, which a Linux terminal pastes
  // with Shift+Insert. Not present on a KVM that predates the flag.
  primary?: boolean;
  os: "windows" | "macos" | "linux" | "unknown";
}

export type TargetSystem = "windows" | "linux" | "macos";

// Live OS Services state as the KVM reports it in every video state.
export interface OsServicesStatus {
  // The KVM has the OS Services USB interface (the switch in the settings).
  enabled: boolean;
  sender?: { version: string; displays: string[] };
  connected: boolean;
  video: boolean;
  // The shown stream follows setVideoSchedule.
  videoSchedule?: boolean;
  // The sender registered its video service; without it the video setting
  // has nothing to act on.
  videoRegistered: boolean;
  // Why the sender's video service faulted, while it is faulted.
  videoError?: string;
  clipboard: boolean;
  // This session negotiated H.265 and the sender shows video without it; a
  // new session takes H.264.
  browserCodecNotOffered?: boolean;
  // The sender waits for its user to approve this KVM's key.
  approvalPending: boolean;
  // This KVM's key, as the sender's approval dialog shows it; empty until
  // the first sender connects.
  fingerprint: string;
  os?: TargetSystem;
}

const noOsServices: OsServicesStatus = {
  enabled: false,
  connected: false,
  video: false,
  videoRegistered: false,
  clipboard: false,
  approvalPending: false,
  fingerprint: "",
};

// The getVideoState reply and every videoInputState event. The OS Services
// fields come only from a device with the os_services capability.
export interface RpcVideoState extends HdmiState {
  source?: VideoSource;
  osServices?: OsServicesStatus;
  guestClipboard?: GuestClipboardState;
  guestTerminal?: boolean;
  guestFile?: GuestFileState;
  guestUpdate?: GuestUpdateState;
}

// Desired state persisted by JetKVM.
export interface OsServicesSettings {
  // The KVM has the OS Services USB interface. Off by default.
  enabled: boolean;
  // The sender of the last approved session, which the KVM records. Absent
  // until a sender has connected once.
  last_sender_version?: string;
  last_sender_at?: string;
  adaptation?: string;
  terminal_enabled: boolean;
  files_enabled: boolean;
  capture_display: string;
  video_enabled: boolean;
  resolution: string;
  display_mode: "mirror" | "extend";
  clipboard_enabled: boolean;
  accessibility_enabled: boolean;
}

export interface OsServicesSettingsEvent {
  sequence: number;
  settings: OsServicesSettings;
}

// File reception advertised by a connected OS Services sender: files
// dropped on the video are written to the guest's Downloads folder, with a home-folder fallback.
export interface GuestFileState {
  receive: boolean;
}

// The newest OS Services release the KVM firmware installs, and the update
// of the connected sender to it. Absent while no release is known.
export interface GuestUpdateState {
  version: string;
  // The connected sender is older than the release.
  available: boolean;
  // The connected sender can install the release's package; otherwise the
  // installer ISO is the way to update.
  installable: boolean;
  // Auto-update is on: the KVM installs the update itself once no browser
  // is connected, so the status card does not offer it. The settings page
  // still can.
  automatic: boolean;
  phase?: "downloading" | "sending" | "installing" | "done" | "failed";
  sent?: number;
  size?: number;
  error?: string;
}

export interface VideoState {
  width: number;
  height: number;
  clientWidth: number;
  clientHeight: number;
  setClientSize: (width: number, height: number) => void;
  setSize: (width: number, height: number) => void;
  hdmiState: HdmiStates;
  videoSource: VideoSource;
  // Decided by the KVM and shown as-is in the info bar.
  osServices: OsServicesStatus;
  guestClipboard: GuestClipboardState | null;
  setGuestClipboard: (state: GuestClipboardState | null) => void;
  // Every reader of a video state payload applies it as one store update.
  applyVideoState: (state: RpcVideoState) => void;
  osServicesSettings: OsServicesSettings | null;
  osServicesSettingsSequence: number;
  // Announcements can arrive out of order; one older than the last applied
  // is dropped. The sequence belongs to one backend process, so a new RPC
  // connection starts it over.
  setOsServicesSettings: (event: OsServicesSettingsEvent) => void;
  resetOsServicesSettings: () => void;

  // True while a connected OS Services sender offers a shell.
  guestTerminal: boolean;
  guestFile: GuestFileState | null;
  guestUpdate: GuestUpdateState | null;
  videoElement: HTMLVideoElement | null;
  setVideoElement: (element: HTMLVideoElement | null) => void;
  containerElement: HTMLElement | null;
  setContainerElement: (element: HTMLElement | null) => void;
}

export const useVideoStore = create<VideoState>(set => ({
  width: 0,
  height: 0,

  clientWidth: 0,
  clientHeight: 0,

  // The video element's client size
  setClientSize: (clientWidth: number, clientHeight: number) => set({ clientWidth, clientHeight }),

  // Resolution
  setSize: (width: number, height: number) => set({ width, height }),

  hdmiState: "connecting",
  videoSource: "physical",
  osServices: noOsServices,
  guestClipboard: null,
  setGuestClipboard: (guestClipboard: GuestClipboardState | null) => set({ guestClipboard }),
  guestTerminal: false,
  guestFile: null,
  guestUpdate: null,

  applyVideoState: (state: RpcVideoState) =>
    set(store => ({
      hdmiState: state.ready ? "ready" : (state.error ?? "connecting"),
      videoSource: state.source ?? store.videoSource,
      // A device without the field (no OS Services) has no OS Services,
      // and the store must not keep the previous device's.
      osServices: state.osServices ?? noOsServices,
      guestClipboard: state.guestClipboard ?? null,
      guestTerminal: state.guestTerminal ?? false,
      guestFile: state.guestFile ?? null,
      guestUpdate: state.guestUpdate ?? null,
    })),

  osServicesSettings: null,
  osServicesSettingsSequence: 0,
  setOsServicesSettings: (event: OsServicesSettingsEvent) =>
    set(state =>
      event.sequence > state.osServicesSettingsSequence
        ? {
            osServicesSettings: event.settings,
            osServicesSettingsSequence: event.sequence,
          }
        : {},
    ),
  resetOsServicesSettings: () => set({ osServicesSettings: null, osServicesSettingsSequence: 0 }),

  videoElement: null,
  setVideoElement: (element: HTMLVideoElement | null) => set({ videoElement: element }),
  containerElement: null,
  setContainerElement: (element: HTMLElement | null) => set({ containerElement: element }),
}));

export interface BacklightSettings {
  max_brightness: number;
  dim_after: number;
  off_after: number;
}

export type VideoScaling = "fit" | "actual";

export interface SettingsState {
  isCursorHidden: boolean;
  setCursorVisibility: (enabled: boolean) => void;

  mouseMode: MouseMode;
  setMouseMode: (mode: MouseMode) => void;

  debugMode: boolean;
  setDebugMode: (enabled: boolean) => void;

  // Add new developer mode state
  developerMode: boolean;
  setDeveloperMode: (enabled: boolean) => void;

  displayRotation: string;
  setDisplayRotation: (rotation: string) => void;

  backlightSettings: BacklightSettings;
  setBacklightSettings: (settings: BacklightSettings) => void;

  pointerArea: PointerArea;
  setPointerArea: (area: PointerArea) => void;

  scrollThrottling: number;
  setScrollThrottling: (value: number) => void;

  invertScroll: boolean;
  setInvertScroll: (value: boolean) => void;

  showPressedKeys: boolean;
  setShowPressedKeys: (show: boolean) => void;

  typeByCharacter: boolean;
  setTypeByCharacter: (enabled: boolean) => void;

  inputLockExplained: boolean;
  setInputLockExplained: (explained: boolean) => void;

  // Video enhancement settings
  videoSaturation: number;
  setVideoSaturation: (value: number) => void;

  videoBrightness: number;
  setVideoBrightness: (value: number) => void;

  videoContrast: number;
  setVideoContrast: (value: number) => void;

  videoScaling: VideoScaling;
  setVideoScaling: (scaling: VideoScaling) => void;

  hideStatusBar: boolean;
  setHideStatusBar: (hide: boolean) => void;

  terminalTheme: TerminalTheme;
  setTerminalTheme: (theme: TerminalTheme) => void;

  keyboardTheme: string;
  setKeyboardTheme: (theme: string) => void;

  keyboardSound: boolean;
  setKeyboardSound: (enabled: boolean) => void;
}

interface KeyWearState {
  presses: Record<string, number>;
  press: (code: string) => void;
}

export const useKeyWearStore = create(
  persist<KeyWearState>(
    set => ({
      presses: {},
      press: code =>
        set(state => ({ presses: { ...state.presses, [code]: (state.presses[code] ?? 0) + 1 } })),
    }),
    { name: "keyWear", storage: createJSONStorage(() => localStorage) },
  ),
);

export const useSettingsStore = create(
  persist<SettingsState>(
    set => ({
      isCursorHidden: false,
      setCursorVisibility: (enabled: boolean) => set({ isCursorHidden: enabled }),

      mouseMode: "absolute",
      setMouseMode: (mode: MouseMode) => set({ mouseMode: mode }),

      debugMode: import.meta.env.DEV,
      setDebugMode: (enabled: boolean) => set({ debugMode: enabled }),

      // Add developer mode with default value
      developerMode: false,
      setDeveloperMode: (enabled: boolean) => set({ developerMode: enabled }),

      displayRotation: "270",
      setDisplayRotation: (rotation: string) => set({ displayRotation: rotation }),

      backlightSettings: {
        max_brightness: 100,
        dim_after: 10000,
        off_after: 50000,
      },
      setBacklightSettings: (settings: BacklightSettings) => set({ backlightSettings: settings }),

      pointerArea: "video",
      setPointerArea: (area: PointerArea) => set({ pointerArea: area }),

      scrollThrottling: 0,
      setScrollThrottling: (value: number) => set({ scrollThrottling: value }),

      invertScroll: false,
      setInvertScroll: (value: boolean) => set({ invertScroll: value }),

      showPressedKeys: true,
      setShowPressedKeys: (show: boolean) => set({ showPressedKeys: show }),

      typeByCharacter: false,
      setTypeByCharacter: (enabled: boolean) => set({ typeByCharacter: enabled }),

      inputLockExplained: false,
      setInputLockExplained: (explained: boolean) => set({ inputLockExplained: explained }),

      // Video enhancement settings with default values (1.0 = normal)
      videoSaturation: 1.0,
      setVideoSaturation: (value: number) => set({ videoSaturation: value }),

      videoBrightness: 1.0,
      setVideoBrightness: (value: number) => set({ videoBrightness: value }),

      videoContrast: 1.0,
      setVideoContrast: (value: number) => set({ videoContrast: value }),

      videoScaling: "fit",
      setVideoScaling: (scaling: VideoScaling) => set({ videoScaling: scaling }),

      hideStatusBar: false,
      setHideStatusBar: (hide: boolean) => set({ hideStatusBar: hide }),

      terminalTheme: "JetKVM",
      setTerminalTheme: terminalTheme => set({ terminalTheme }),

      keyboardTheme: "default",
      setKeyboardTheme: (theme: string) => set({ keyboardTheme: theme }),

      keyboardSound: true,
      setKeyboardSound: (enabled: boolean) => set({ keyboardSound: enabled }),
    }),
    {
      name: "settings",
      storage: createJSONStorage(() => localStorage),
    },
  ),
);

export function useMouseMode(): MouseMode {
  const chosen = useSettingsStore(state => state.mouseMode);
  const mice = useMouseStore(state => state.mice);
  const other = chosen === "absolute" ? "relative" : "absolute";
  return !mice[chosen] && mice[other] ? other : chosen;
}

export interface RemoteVirtualMediaState {
  source: "HTTP" | "Storage" | "Builtin" | null;
  mode: "CDROM" | "Disk" | null;
  filename: string | null;
  url: string | null;
  path: string | null;
  size: number | null;
}

interface MountMediaState {
  remoteVirtualMediaState: RemoteVirtualMediaState | null;
  setRemoteVirtualMediaState: (state: MountMediaState["remoteVirtualMediaState"]) => void;
}

export const useMountMediaStore = create<MountMediaState>(set => ({
  remoteVirtualMediaState: null,
  setRemoteVirtualMediaState: (state: MountMediaState["remoteVirtualMediaState"]) =>
    set({ remoteVirtualMediaState: state }),
}));

// downloadToStorage on a device with removable storage: one file streamed
// from a URL onto its card. videoPaused is true while the transfer holds
// video off.
export interface StorageDownloadState {
  state: "idle" | "downloading" | "done" | "error";
  filename: string;
  bytes: number;
  total: number;
  reused: boolean;
  videoPaused: boolean;
  error: string;
}

export interface StorageDownloadStore {
  download: StorageDownloadState | null;
  setDownload: (download: StorageDownloadState | null) => void;
}

export const useStorageDownloadStore = create<StorageDownloadStore>(set => ({
  download: null,
  setDownload: download => set({ download }),
}));

export interface KeyboardLedState {
  num_lock: boolean;
  caps_lock: boolean;
  scroll_lock: boolean;
  compose: boolean;
  kana: boolean;
  shift: boolean; // Optional, as not all keyboards have a shift LED
}

export const hidKeyBufferSize = 6;

export interface KeysDownState {
  modifier: number;
  keys: number[];
}

export type USBStates = "configured" | "attached" | "not attached" | "suspended" | "addressed";

export interface HidState {
  keyboardLedState: KeyboardLedState;
  setKeyboardLedState: (state: KeyboardLedState) => void;

  keysDownState: KeysDownState;
  setKeysDownState: (state: KeysDownState) => void;

  isVirtualKeyboardEnabled: boolean;
  setVirtualKeyboardEnabled: (enabled: boolean) => void;

  isPasteInProgress: boolean;
  setPasteModeEnabled: (enabled: boolean) => void;

  usbState: USBStates;
  setUsbState: (state: USBStates) => void;
}

export const useHidStore = create<HidState>(set => ({
  keyboardLedState: {
    num_lock: false,
    caps_lock: false,
    scroll_lock: false,
    compose: false,
    kana: false,
    shift: false,
  } as KeyboardLedState,
  setKeyboardLedState: (ledState: KeyboardLedState): void => set({ keyboardLedState: ledState }),

  keysDownState: { modifier: 0, keys: [0, 0, 0, 0, 0, 0] } as KeysDownState,
  setKeysDownState: (state: KeysDownState): void => set({ keysDownState: state }),

  isVirtualKeyboardEnabled: false,
  setVirtualKeyboardEnabled: (enabled: boolean): void => set({ isVirtualKeyboardEnabled: enabled }),

  isPasteInProgress: false,
  setPasteModeEnabled: (enabled: boolean): void => set({ isPasteInProgress: enabled }),

  // Add these new properties for USB state
  usbState: "not attached",
  setUsbState: (state: USBStates) => set({ usbState: state }),
}));

export const useUserStore = create<UserState>(set => ({
  user: null,
  setUser: user => set({ user }),
}));

export interface OtaState {
  updating: boolean;
  error: string | null;

  metadataFetchedAt: string | null;

  // App update
  appUpdatePending: boolean;

  appDownloadProgress: number;
  appDownloadFinishedAt: string | null;

  appVerificationProgress: number;
  appVerifiedAt: string | null;

  appUpdateProgress: number;
  appUpdatedAt: string | null;

  // System update
  systemUpdatePending: boolean;

  systemDownloadProgress: number;
  systemDownloadFinishedAt: string | null;

  systemVerificationProgress: number;
  systemVerifiedAt: string | null;

  systemUpdateProgress: number;
  systemUpdatedAt: string | null;
}

interface UpdateState {
  otaState: OtaState;
  setOtaState: (state: OtaState) => void;
  updateAvailable: boolean;
  setUpdateAvailable: (available: boolean) => void;
}

export const useUpdateStore = create<UpdateState>(set => ({
  setOtaState: state => set({ otaState: state }),
  updateAvailable: false,
  setUpdateAvailable: available => set({ updateAvailable: available }),
  otaState: {
    updating: false,
    error: null,
    metadataFetchedAt: null,
    appUpdatePending: false,
    systemUpdatePending: false,
    appDownloadProgress: 0,
    appDownloadFinishedAt: null,
    appVerificationProgress: 0,
    appVerifiedAt: null,
    systemDownloadProgress: 0,
    systemDownloadFinishedAt: null,
    systemVerificationProgress: 0,
    systemVerifiedAt: null,
    appUpdateProgress: 0,
    appUpdatedAt: null,
    systemUpdateProgress: 0,
    systemUpdatedAt: null,
  },
}));

export type UsbConfigModalViews = "updateUsbConfig" | "updateUsbConfigSuccess";

export interface UsbConfigModalState {
  modalView: UsbConfigModalViews;
  errorMessage: string | null;
  setModalView: (view: UsbConfigModalViews) => void;
  setErrorMessage: (message: string | null) => void;
}

export interface UsbConfigState {
  vendor_id: string;
  product_id: string;
  serial_number: string;
  manufacturer: string;
  product: string;
  configuration: string;
}

export const useUsbConfigModalStore = create<UsbConfigModalState>(set => ({
  modalView: "updateUsbConfig",
  errorMessage: null,
  setModalView: (view: UsbConfigModalViews) => set({ modalView: view }),
  setErrorMessage: (message: string | null) => set({ errorMessage: message }),
}));

export type LocalAuthModalViews =
  | "createPassword"
  | "deletePassword"
  | "updatePassword"
  | "creationSuccess"
  | "deleteSuccess"
  | "updateSuccess";

export interface LocalAuthModalState {
  modalView: LocalAuthModalViews;
  setModalView: (view: LocalAuthModalViews) => void;
}

export const useLocalAuthModalStore = create<LocalAuthModalState>(set => ({
  modalView: "createPassword",
  setModalView: (view: LocalAuthModalViews) => set({ modalView: view }),
}));

export interface DeviceState {
  appVersion: string | null;
  systemVersion: string | null;
  // null until the device reports them on this RPC channel.
  capabilities: Set<string> | null;

  setAppVersion: (version: string) => void;
  setSystemVersion: (version: string) => void;
  setCapabilities: (capabilities: string[] | null) => void;
}

// Optional device features reported by getDeviceCapabilities.
export type Capability =
  | "shell"
  | "extensions"
  | "usb_serial"
  | "custom_edid"
  | "upload_channel"
  | "video_during_update" // video keeps streaming while an update installs
  | "removable_storage" // images live on a card that can be missing or unformatted
  | "wifi" // Wi-Fi networks and frequency band
  | "http_proxy" // network settings the device can change
  | "domain"
  | "mdns"
  | "ipv6"
  | "tls" // HTTPS listener with a selectable certificate
  | "local_loopback" // web UI can be limited to the loopback interface
  | "log_level" // default log level can be changed
  | "tailscale" // Tailscale client
  | "os_services" // USB link to the OS Services sender on the remote host (clipboard, file drop, shell)
  | "storage_download"; // device downloads an image from a URL into its storage

export const useDeviceStore = create<DeviceState>(set => ({
  appVersion: null,
  systemVersion: null,
  capabilities: null,

  setAppVersion: (version: string) => set({ appVersion: version }),
  setSystemVersion: (version: string) => set({ systemVersion: version }),
  setCapabilities: capabilities => set({ capabilities: capabilities && new Set(capabilities) }),
}));

// Whether the connected device reported a capability in getDeviceCapabilities.
export const useCapability = (name: Capability) =>
  useDeviceStore(state => state.capabilities?.has(name) ?? false);

export interface TerminalState {
  terminator: string | null;

  setTerminator: (version: string) => void;
}

export const useTerminalStore = create<TerminalState>(set => ({
  terminator: null,

  setTerminator: (version: string) => set({ terminator: version }),
}));

export type RFC3339Time = string;

export interface DhcpLease {
  ip?: string;
  netmask?: string;
  broadcast?: string;
  ttl?: number;
  mtu?: number;
  hostname?: string;
  domain?: string;
  bootp_next_server?: string;
  bootp_server_name?: string;
  bootp_file?: string;
  timezone?: string;
  routers?: string[];
  dns_servers?: string[];
  ntp_servers?: string[];
  lpr_servers?: string[];
  _time_servers?: string[];
  _name_servers?: string[];
  _log_servers?: string[];
  _cookie_servers?: string[];
  _wins_servers?: string[];
  _swap_server?: string;
  bootsize?: number;
  root_path?: string;
  lease?: number; // Go time.Duration, in nanoseconds
  lease_expiry?: RFC3339Time;
  dhcp_type?: string;
  server_id?: string;
  reason?: string;
  tftp?: string;
  bootfile?: string;
  dhcp_client?: string;
}

export interface IPv6Address {
  address: string;
  prefix: string;
  valid_lifetime: RFC3339Time | null;
  preferred_lifetime: RFC3339Time | null;
  scope: number;
  flags: number;
  flag_secondary?: boolean;
  flag_permanent?: boolean;
  flag_temporary?: boolean;
  flag_stable_privacy?: boolean;
  flag_deprecated?: boolean;
  flag_optimistic?: boolean;
  flag_dad_failed?: boolean;
  flag_tentative?: boolean;
}

export interface PublicIP {
  ip: string;
  last_updated: Date;
}

export interface TailscalePeer {
  hostName: string;
  dnsName: string;
  tailscaleIPs: string[];
  online: boolean;
  os: string;
}

export interface TailscaleStatus {
  hasStoredState?: boolean;
  installed: boolean;
  builtin?: boolean;
  enabled?: boolean;
  running: boolean;
  backendState?: string;
  authURL?: string;
  controlURL?: string;
  tailnet?: string;
  self?: TailscalePeer;
  health?: string[];
  certDomains?: string[];
  exitNode?: { enabled: boolean; approved: boolean; error?: string };
  error?: string;
}

export interface NetbirdStatus {
  hasStoredState?: boolean;
  enabled: boolean;
  state: "stopped" | "connecting" | "needs-login" | "connected";
  managementURL: string;
  loginURL?: string;
  loginCode?: string;
  loginEndsAt?: string;
  dnsName?: string;
  ipv4?: string;
  ipv6?: string;
  error?: string;
}

export interface VncViewer {
  address: string;
  mode: "h264" | "jpeg" | "raw";
  encrypted: boolean;
}

export interface VncState {
  enabled: boolean;
  port: number;
  vncPassword: boolean;
  maxViewers: number;
  viewers: VncViewer[];
  error?: string;
}

export interface LocalAccess {
  enabled: boolean;
  remoteSession: boolean;
}

export interface NetworkState {
  interface_name?: string;
  mac_address?: string;
  ipv4_address?: string;
  ipv4_addresses?: string[];
  ipv6_address?: string;
  ipv6_addresses?: IPv6Address[];
  ipv6_link_local?: string;
  ipv6_gateway?: string;
  dhcp_lease?: DhcpLease;
  hostname?: string;

  setNetworkState: (state: NetworkState) => void;
}

export type IPv6Mode = "disabled" | "slaac" | "static" | "link_local" | "unknown";
export type IPv4Mode = "disabled" | "static" | "dhcp" | "unknown";
export type LLDPMode = "disabled" | "basic" | "all" | "unknown";
export type mDNSMode = "disabled" | "auto" | "ipv4_only" | "ipv6_only" | "unknown";
export type TimeSyncMode = "ntp_only" | "ntp_and_http" | "http_only" | "custom" | "unknown";

export interface IPv4StaticConfig {
  address: string;
  netmask: string;
  gateway: string;
  dns: string[];
}

export interface IPv6StaticConfig {
  prefix: string;
  gateway: string;
  dns: string[];
}

export interface NetworkSettings {
  dhcp_client?: string;
  hostname: string | null;
  domain: string | null;
  http_proxy: string | null;
  ipv4_mode: IPv4Mode;
  ipv4_static?: IPv4StaticConfig;
  ipv6_mode: IPv6Mode;
  ipv6_static?: IPv6StaticConfig;
  lldp_mode: LLDPMode;
  lldp_tx_tlvs: string[];
  mdns_mode: mDNSMode;
  time_sync_mode: TimeSyncMode;
  time_sync_ordering?: string[];
  time_sync_disable_fallback?: boolean;
  time_sync_parallel?: number;
  time_sync_ntp_servers?: string[];
  time_sync_http_urls?: string[];
}

export const useNetworkStateStore = create<NetworkState>(set => ({
  setNetworkState: (state: NetworkState) =>
    set(({ setNetworkState }) => ({ ...state, setNetworkState }), true),
}));

export interface KeySequenceStep {
  keys: string[];
  modifiers: string[];
  delay: number;
}

export interface KeySequence {
  id: string;
  name: string;
  steps: KeySequenceStep[];
  sortOrder?: number;
}

export interface MacrosState {
  macros: KeySequence[];
  loading: boolean;
  initialized: boolean;
  loadMacros: () => Promise<void>;
  saveMacros: (macros: KeySequence[]) => Promise<void>;
  sendFn:
    | ((method: string, params: unknown, callback?: (resp: JsonRpcResponse) => void) => void)
    | null;
  setSendFn: (
    sendFn: (method: string, params: unknown, callback?: (resp: JsonRpcResponse) => void) => void,
  ) => void;
}

export const generateMacroId = () => {
  return Math.random().toString(36).substring(2, 9);
};

export const useMacrosStore = create<MacrosState>((set, get) => ({
  macros: [],
  loading: false,
  initialized: false,
  sendFn: null,

  setSendFn: sendFn => {
    set({ sendFn });
  },

  loadMacros: async () => {
    if (get().initialized) return;

    const { sendFn } = get();
    if (!sendFn) {
      console.warn("JSON-RPC send function not available.");
      return;
    }

    set({ loading: true });

    try {
      await new Promise<void>((resolve, reject) => {
        sendFn("getKeyboardMacros", {}, (response: JsonRpcResponse) => {
          if (response.error) {
            console.error("Error loading macros:", response.error);
            reject(new Error(response.error.message));
            return;
          }

          const macros = (response.result as KeySequence[]) || [];

          const sortedMacros = [...macros].sort((a, b) => {
            if (a.sortOrder !== undefined && b.sortOrder !== undefined) {
              return a.sortOrder - b.sortOrder;
            }
            if (a.sortOrder !== undefined) return -1;
            if (b.sortOrder !== undefined) return 1;
            return 0;
          });

          set({
            macros: sortedMacros,
            initialized: true,
          });

          resolve();
        });
      });
    } catch (error) {
      console.error("Failed to load macros:", error);
    } finally {
      set({ loading: false });
    }
  },

  saveMacros: async (macros: KeySequence[]) => {
    const { sendFn } = get();
    if (!sendFn) {
      console.warn("JSON-RPC send function not available.");
      throw new Error("JSON-RPC send function not available");
    }

    if (!get().initialized) {
      throw new Error("Cannot save: the macros of the device are not loaded");
    }

    if (macros.length > MAX_TOTAL_MACROS) {
      console.error(`Cannot save: exceeded maximum of ${MAX_TOTAL_MACROS} macros`);
      throw new Error(`Cannot save: exceeded maximum of ${MAX_TOTAL_MACROS} macros`);
    }

    for (const macro of macros) {
      if (macro.steps.length > MAX_STEPS_PER_MACRO) {
        console.error(
          `Cannot save: macro "${macro.name}" exceeds maximum of ${MAX_STEPS_PER_MACRO} steps`,
        );
        throw new Error(
          `Cannot save: macro "${macro.name}" exceeds maximum of ${MAX_STEPS_PER_MACRO} steps`,
        );
      }
    }

    set({ loading: true });

    try {
      const macrosWithSortOrder = macros.map((macro, index) => ({
        ...macro,
        sortOrder: macro.sortOrder !== undefined ? macro.sortOrder : index,
      }));

      const response = await new Promise<JsonRpcResponse>(resolve => {
        sendFn(
          "setKeyboardMacros",
          { params: { macros: macrosWithSortOrder } },
          (response: JsonRpcResponse) => {
            resolve(response);
          },
        );
      });

      if (response.error) {
        console.error("Error saving macros:", response.error);
        const errorMessage =
          typeof response.error.data === "string"
            ? response.error.data
            : response.error.message || "Failed to save macros";
        throw new Error(errorMessage);
      }

      // Only update the store if the request was successful
      set({ macros: macrosWithSortOrder });
    } catch (error) {
      console.error("Failed to save macros:", error);
      throw error;
    } finally {
      set({ loading: false });
    }
  },
}));

export interface FailsafeModeState {
  isFailsafeMode: boolean;
  reason: string; // "video", "network", etc.
  setFailsafeMode: (active: boolean, reason: string) => void;
}

export const useFailsafeModeStore = create<FailsafeModeState>(set => ({
  isFailsafeMode: false,
  reason: "",
  setFailsafeMode: (active, reason) => set({ isFailsafeMode: active, reason }),
}));

export interface AgentActivity {
  token: string;
  client: string;
  action: string;
  pointer?: { x: number; y: number };
  click?: boolean;
  dragFrom?: { x: number; y: number };
}

export interface RpcApiAccess {
  enabled: boolean;
  mcpEnabled?: boolean;
  personControl: boolean;
}

export interface AgentState {
  apiEnabled: boolean;
  mcpEnabled?: boolean;
  activity: AgentActivity | null;
  active: boolean;
  pointer: {
    x: number;
    y: number;
    clicks: number;
    dragFrom?: { x: number; y: number };
  } | null;
  otherTokens: number;
  personControl: boolean;
  videoShown: boolean;
  nudge: number;
  applyActivity: (activity: AgentActivity) => void;
  setApiAccess: (access: RpcApiAccess | null) => void;
  setPersonControl: (personControl: boolean) => void;
  setVideoShown: (videoShown: boolean) => void;
  noteBlockedInput: () => void;
}

const agentIdleMs = 20_000;
const agentLastSeen = new Map<string, number>();
let agentIdleTimer: ReturnType<typeof setTimeout> | undefined;

export const agentWatching = (state: AgentState) =>
  state.active && !state.personControl && state.videoShown;

export const useAgentStore = create<AgentState>((set, get) => ({
  apiEnabled: false,
  activity: null,
  active: false,
  pointer: null,
  otherTokens: 0,
  personControl: false,
  videoShown: false,
  nudge: 0,
  applyActivity: activity => {
    if (get().mcpEnabled === false && activity.client !== "api") return;
    const now = Date.now();
    agentLastSeen.set(activity.token, now);
    for (const [token, seen] of agentLastSeen) {
      if (now - seen > agentIdleMs) agentLastSeen.delete(token);
    }

    const previous = get().pointer;
    const pointer = activity.pointer
      ? {
          ...activity.pointer,
          clicks: (previous?.clicks ?? 0) + (activity.click ? 1 : 0),
          dragFrom: activity.dragFrom,
        }
      : previous;
    set({ activity, active: true, pointer, otherTokens: agentLastSeen.size - 1 });

    clearTimeout(agentIdleTimer);
    agentIdleTimer = setTimeout(() => {
      agentLastSeen.clear();
      set({ active: false, pointer: null, otherTokens: 0 });
    }, agentIdleMs);
  },
  setApiAccess: access => {
    const apiEnabled = !!access?.enabled;
    // Older firmware only has a single switch for agents and scripts.
    const mcpEnabled =
      typeof access?.mcpEnabled === "boolean" ? apiEnabled && access.mcpEnabled : undefined;
    const personControl = !!(apiEnabled && access?.personControl);
    if (!apiEnabled || (mcpEnabled === false && get().activity?.client !== "api")) {
      // Return input immediately instead of waiting for the agent idle timeout.
      clearTimeout(agentIdleTimer);
      agentLastSeen.clear();
      set({ active: false, activity: null, pointer: null, otherTokens: 0 });
    }
    set({ apiEnabled, mcpEnabled, personControl });
  },
  setPersonControl: personControl => set({ personControl }),
  setVideoShown: videoShown => set({ videoShown }),
  noteBlockedInput: () => set(state => ({ nudge: state.nudge + 1 })),
}));
