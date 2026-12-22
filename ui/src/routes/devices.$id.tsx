import { FocusTrap } from "focus-trap-react";
import { motion, AnimatePresence } from "framer-motion";
import { lazy, useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Outlet,
  useLoaderData,
  useLocation,
  useOutlet,
  useParams,
  useSearchParams,
} from "react-router";
import type { LoaderFunction, LoaderFunctionArgs, Params } from "react-router";
import { useInterval, useMediaQuery } from "usehooks-ts";

import api from "@/api";
import { cx } from "@/cva.config";
import { checkAuth, isInCloud, isOnDevice } from "@/main";
import { CLOUD_API } from "@/ui.config";
import type { VersionInfo as LocalVersion } from "@/utils/jsonrpc";
import { NavbarBrand, NavbarUser } from "@components/Header";
import { Sheet } from "@components/Sheet";
import TypingField from "@components/TypingField";
import WebRTCVideo from "@components/WebRTCVideo";
import {
  KeyboardLedState,
  KeysDownState,
  NetworkState,
  OtaState,
  PostRebootAction,
  StorageDownloadState,
  USBStates,
  useHidStore,
  useStorageDownloadStore,
  useNetworkStateStore,
  User,
  useRTCStore,
  useSettingsStore,
  useUiStore,
  useUpdateStore,
  useVideoStore,
  RpcVideoState,
  VideoState,
  useFailsafeModeStore,
  useAgentStore,
  AgentActivity,
  useCapability,
  useDeviceStore,
  useMouseStore,
} from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { useHiddenVideoStreamPause } from "@hooks/useHiddenVideoStreamPause";
import { holdRpcEvents, JsonRpcRequest, JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import usePhoneLayout from "@hooks/usePhoneLayout";
const ConnectionStatsSidebar = lazy(() => import("@components/sidebar/connectionStats"));
const Terminal = lazy(() => import("@components/Terminal"));
const UpdateInProgressStatusCard = lazy(() => import("@components/UpdateInProgressStatusCard"));
import { pathUsage, type PathBaselines } from "@/connection/quality";
import { useConnectionStatsStore } from "@/connection/store";
import { useConnectionStats } from "@/connection/useConnectionStats";
import { useDiagnosisEngine } from "@/diagnosis/useDiagnosisEngine";
import notifications from "@/notifications";
import { registerTestHandlers, cleanupTestHooks } from "@/test/testHooks";
import { useSignaling } from "@/webrtc/signaling";
import { FailSafeModeOverlay } from "@components/FailSafeModeOverlay";
import GuestFileTransferStatusCard from "@components/GuestFileTransferStatusCard";
import GuestUpdateStatusCard from "@components/GuestUpdateStatusCard";
import Modal from "@components/Modal";
import { parsePointerType, syncUsbDevices } from "@components/UsbDeviceFixes";
import type { UsbDeviceConfig } from "@components/UsbDeviceSetting";
import { RebootingOverlay } from "@components/VideoOverlay";
import { doRpcHidHandshake, useHidRpc } from "@hooks/useHidRpc";
import { useHostMediaStore } from "@hooks/useHostMedia";
import useKeyboard, { handleKeyboardMessage } from "@hooks/useKeyboard";
import { m } from "@localizations/messages.js";

export type AuthMode = "password" | "noPassword" | null;

interface LocalLoaderResp {
  authMode: AuthMode;
}

interface CloudLoaderResp {
  deviceName: string;
  user: User | null;
  iceConfig: {
    iceServers: { credential?: string; urls: string | string[]; username?: string };
  } | null;
}

export interface LocalDevice {
  authMode: AuthMode;
  deviceId: string;
}

const deviceLoader = async () => {
  const device = await checkAuth();
  return { authMode: device.authMode } as LocalLoaderResp;
};

const cloudLoader = async (params: Params<string>): Promise<CloudLoaderResp> => {
  const user = await checkAuth();
  const iceResp = await api.POST(`${CLOUD_API}/webrtc/ice_config`);
  const iceConfig = await iceResp.json();
  const deviceResp = await api.GET(`${CLOUD_API}/devices/${params.id}`);

  if (!deviceResp.ok) {
    if (deviceResp.status === 404) {
      throw new Response("Device not found", { status: 404 });
    }

    throw new Error("Error fetching device");
  }

  const { device } = (await deviceResp.json()) as {
    device: { id: string; name: string; user: { googleId: string } };
  };

  return { user, iceConfig, deviceName: device.name || device.id } as CloudLoaderResp;
};

function openDataChannel(peerConnection: RTCPeerConnection | null, label: string) {
  if (!peerConnection || peerConnection.signalingState === "closed") return null;
  return peerConnection.createDataChannel(label);
}

const loader: LoaderFunction = ({ params }: LoaderFunctionArgs) => {
  return isOnDevice ? deviceLoader() : cloudLoader(params);
};

export default function KvmIdRoute() {
  const setCapabilities = useDeviceStore(state => state.setCapabilities);
  const setAppVersion = useDeviceStore(state => state.setAppVersion);
  const setSystemVersion = useDeviceStore(state => state.setSystemVersion);
  const loaderResp = useLoaderData();
  // Depending on the mode, we set the appropriate variables
  const user = "user" in loaderResp ? loaderResp.user : null;
  const deviceName = "deviceName" in loaderResp ? loaderResp.deviceName : null;
  const iceConfig = "iceConfig" in loaderResp ? loaderResp.iceConfig : null;
  const authMode = "authMode" in loaderResp ? loaderResp.authMode : null;

  const params = useParams() as { id: string };
  useHiddenVideoStreamPause();
  const {
    connectionStatsOpen,
    setConnectionStatsOpen,
    disableVideoFocusTrap,
    setDisableVideoFocusTrap,
    rebootState,
    setRebootState,
    setUsbSerialConsoleEnabled,
  } = useUiStore();
  const [queryParams] = useSearchParams();

  const typeByCharacter = useSettingsStore(state => state.typeByCharacter);
  const [typingField, setTypingField] = useState<HTMLTextAreaElement | null>(null);
  const isPhone = usePhoneLayout();
  // The 400px sidebar needs to leave 432px for the action bar with an account menu.
  const sidebarFits = useMediaQuery("(min-width: 832px)");
  const statsInSheet = isPhone || !sidebarFits;

  const {
    peerConnection,
    setPeerConnection,
    setMediaStream,
    bumpMediaStreamTrackVersion,
    setRpcDataChannel,
    rpcDataChannel,
    setTransceiver,
    setRpcHidChannel,
    setRpcHidUnreliableNonOrderedChannel,
    setRpcHidUnreliableChannel,
    setRpcHidProtocolVersion,
    terminalChannel,
    setTerminalChannel,
  } = useRTCStore();

  const location = useLocation();
  const [displayHostname, setDisplayHostname] = useState<string | null>(null);

  const { otaState, setOtaState } = useUpdateStore();
  const setStorageDownload = useStorageDownloadStore(state => state.setDownload);

  // Everything that must be part of the initial offer is attached here; the
  // signaling adapter owns the peer connection itself.
  const attachPeerConnection = useCallback(
    (pc: RTCPeerConnection) => {
      pc.ontrack = function (event) {
        // Assemble a single canonical MediaStream from every incoming track.
        // We don't trust event.streams[0]: when the answer SDP omits a=msid
        // for a track (pion does this for audio in some configurations),
        // Firefox hands us a fresh synthetic stream that would overwrite the
        // canonical one and strip tracks already attached to it.
        let stream = useRTCStore.getState().mediaStream;
        if (!stream) {
          stream = new MediaStream();
          setMediaStream(stream);
        }
        if (!stream.getTracks().some(t => t.id === event.track.id)) {
          stream.addTrack(event.track);
          bumpMediaStreamTrackVersion();
        }
      };

      setTransceiver(pc.addTransceiver("video", { direction: "recvonly" }));
      // Always offer audio; the backend gates it on device config and leaves
      // the m-line inactive when disabled.
      const hostMedia = useHostMediaStore.getState();
      hostMedia.stopAll();
      hostMedia.setAudioSender(pc.addTransceiver("audio", { direction: "sendrecv" }).sender);

      const rpcHidChannel = pc.createDataChannel("hidrpc");
      rpcHidChannel.binaryType = "arraybuffer";
      rpcHidChannel.onclose = () => console.log("rpcHidChannel has closed");
      rpcHidChannel.onerror = (ev: Event) =>
        console.error(`Error on rpcHidChannel '${rpcHidChannel.label}': ${ev.type}`);
      rpcHidChannel.onopen = () => {
        setRpcHidChannel(rpcHidChannel);
      };
      doRpcHidHandshake(rpcHidChannel, setRpcHidProtocolVersion);

      const rpcDataChannel = pc.createDataChannel("rpc");
      holdRpcEvents(rpcDataChannel);
      rpcDataChannel.onclose = () => {
        console.log("rpcDataChannel has closed");
        setRpcDataChannel(null);
      };
      rpcDataChannel.onerror = (ev: Event) =>
        console.error(`Error on DataChannel '${rpcDataChannel.label}': ${ev.type}`);
      rpcDataChannel.onopen = () => {
        setRpcDataChannel(rpcDataChannel);
      };

      const rpcHidUnreliableChannel = pc.createDataChannel("hidrpc-unreliable-ordered", {
        ordered: true,
        maxRetransmits: 0,
      });
      rpcHidUnreliableChannel.binaryType = "arraybuffer";
      rpcHidUnreliableChannel.onclose = () => console.log("rpcHidUnreliableChannel has closed");
      rpcHidUnreliableChannel.onerror = (ev: Event) =>
        console.error(
          `Error on rpcHidUnreliableChannel '${rpcHidUnreliableChannel.label}': ${ev.type}`,
        );
      rpcHidUnreliableChannel.onopen = () => {
        setRpcHidUnreliableChannel(rpcHidUnreliableChannel);
      };

      const rpcHidUnreliableNonOrderedChannel = pc.createDataChannel(
        "hidrpc-unreliable-nonordered",
        {
          ordered: false,
          maxRetransmits: 0,
        },
      );
      rpcHidUnreliableNonOrderedChannel.binaryType = "arraybuffer";
      rpcHidUnreliableNonOrderedChannel.onclose = () =>
        console.log("rpcHidUnreliableNonOrderedChannel has closed");
      rpcHidUnreliableNonOrderedChannel.onerror = (ev: Event) =>
        console.error(
          `Error on rpcHidUnreliableNonOrderedChannel '${rpcHidUnreliableNonOrderedChannel.label}': ${ev.type}`,
        );
      rpcHidUnreliableNonOrderedChannel.onopen = () => {
        setRpcHidUnreliableNonOrderedChannel(rpcHidUnreliableNonOrderedChannel);
      };
    },
    [
      bumpMediaStreamTrackVersion,
      setMediaStream,
      setRpcDataChannel,
      setRpcHidChannel,
      setRpcHidUnreliableNonOrderedChannel,
      setRpcHidUnreliableChannel,
      setRpcHidProtocolVersion,
      setTransceiver,
    ],
  );

  useEffect(() => {
    if (!peerConnection) return;
    const { audioSender } = useHostMediaStore.getState();
    return () => {
      const current = useHostMediaStore.getState();
      if (current.audioSender !== audioSender) return;
      current.setAudioSender(null);
      current.stopAll();
    };
  }, [peerConnection]);

  // We only use STUN or TURN servers if we're in the cloud
  const iceServers = useMemo(
    () => (isInCloud && iceConfig?.iceServers ? [iceConfig.iceServers] : undefined),
    [iceConfig?.iceServers],
  );

  const { connect: setupPeerConnection, socketOpen } = useSignaling({
    deviceId: params.id,
    iceServers,
    onPeerConnection: attachPeerConnection,
  });

  useConnectionStats();
  useDiagnosisEngine({
    deviceId: params.id,
    socketOpen,
    paused: location.pathname.includes("other-session"),
  });

  // For some reason, we have to have this unmount separate from the cleanup effect above
  useEffect(() => {
    return () => {
      setConnectionStatsOpen(false);
      setPeerConnection(null);
      setRpcDataChannel(null);
      setRpcHidChannel(null);
      setRpcHidUnreliableChannel(null);
      setRpcHidUnreliableNonOrderedChannel(null);
      setRpcHidProtocolVersion(null);
      setTerminalChannel(null);
      setCapabilities(null);
      useUiStore.getState().setActiveExtension("");
    };
  }, [
    setPeerConnection,
    setConnectionStatsOpen,
    setRpcDataChannel,
    setRpcHidChannel,
    setRpcHidUnreliableChannel,
    setRpcHidUnreliableNonOrderedChannel,
    setRpcHidProtocolVersion,
    setTerminalChannel,
    setCapabilities,
  ]);

  const relayReportPeer = useRef<RTCPeerConnection | null>(null);
  const relayBaselines = useRef<PathBaselines>(new Map());

  useInterval(() => {
    const { last, peerConnection: statsPeer } = useConnectionStatsStore.getState();
    if (!last?.relayed) return;

    if (relayReportPeer.current !== statsPeer) {
      relayReportPeer.current = statsPeer;
      relayBaselines.current = new Map();
    }

    api
      .POST(`${CLOUD_API}/webrtc/turn_activity`, pathUsage(relayBaselines.current, last))
      .catch(() => {});
  }, 10000);

  const setNetworkState = useNetworkStateStore(state => state.setNetworkState);
  const applyVideoState = useVideoStore(state => state.applyVideoState);
  const setOsServicesSettings = useVideoStore(state => state.setOsServicesSettings);
  const resetOsServicesSettings = useVideoStore(state => state.resetOsServicesSettings);

  // The session negotiated H.265 and the OS Services sender shows video
  // without it. The codec of a session is fixed, and a new session takes
  // H.264 for this sender, so the page loads again, as it does after a change
  // of the codec setting. At most one reload a minute, so that a KVM that
  // keeps reporting the state cannot make the page load in a loop.
  const browserCodecNotOffered = useVideoStore(
    state => state.osServices.browserCodecNotOffered === true,
  );
  useEffect(() => {
    if (!browserCodecNotOffered) return;
    const key = "osServicesCodecReload";
    let last = 0;
    try {
      last = Number(sessionStorage.getItem(key)) || 0;
    } catch {
      // Without storage the page reloads without the limit.
    }
    if (Date.now() - last < 60_000) return;
    try {
      sessionStorage.setItem(key, String(Date.now()));
    } catch {
      // See above.
    }
    window.location.reload();
  }, [browserCodecNotOffered]);
  const setKeyboardLedState = useHidStore(state => state.setKeyboardLedState);
  const setKeysDownState = useHidStore(state => state.setKeysDownState);
  const setUsbState = useHidStore(state => state.setUsbState);
  const { isFailsafeMode, reason: failsafeReason, setFailsafeMode } = useFailsafeModeStore();
  const applyAgentActivity = useAgentStore(state => state.applyActivity);
  const setPersonControl = useAgentStore(state => state.setPersonControl);

  // Keyboard handler for E2E tests
  const { handleKeyPress, pauseKeepAlive } = useKeyboard();
  const rpcHidProtocolVersion = useRTCStore(state => state.rpcHidProtocolVersion);

  const { reportAbsMouseEvent, reportWheelEvent } = useHidRpc(handleKeyboardMessage);

  const [hasUpdated, setHasUpdated] = useState(false);
  const { navigateTo } = useDeviceUiNavigation();

  function onJsonRpcRequest(resp: JsonRpcRequest) {
    if (resp.method === "otherSessionConnected") {
      navigateTo("/other-session");
    }

    if (resp.method === "usbState") {
      const usbState = resp.params as unknown as USBStates;
      console.debug("Setting USB state", usbState);
      setUsbState(usbState);
    }

    if (resp.method === "videoInputState") {
      applyVideoState(resp.params as unknown as RpcVideoState);
    }

    if (resp.method === "apiActivity") {
      applyAgentActivity(resp.params as unknown as AgentActivity);
    }

    if (resp.method === "apiAccessState") {
      const access = resp.params as unknown as { enabled: boolean; personControl: boolean };
      setPersonControl(access.enabled && access.personControl);
    }

    if (resp.method === "osServicesSettings") {
      setOsServicesSettings(
        resp.params as unknown as Parameters<VideoState["setOsServicesSettings"]>[0],
      );
    }

    if (resp.method === "networkState") {
      console.debug("Setting network state", resp.params);
      const state = resp.params as NetworkState;
      setNetworkState(state);
      if (state.hostname) setDisplayHostname(state.hostname);
    }

    if (resp.method === "keyboardLedState") {
      const ledState = resp.params as KeyboardLedState;
      console.debug("Setting keyboard led state", ledState);
      setKeyboardLedState(ledState);
    }

    if (resp.method === "keysDownState") {
      const downState = resp.params as KeysDownState;
      console.debug("Setting key down state:", downState);
      setKeysDownState(downState);
    }

    if (resp.method === "storageDownloadState") {
      setStorageDownload(resp.params as StorageDownloadState);
    }

    if (resp.method === "otaState") {
      const otaState = resp.params as OtaState;
      console.debug("Setting OTA state", otaState);
      setOtaState(otaState);

      if (otaState.updating === true) {
        setHasUpdated(true);
      }

      if (hasUpdated && otaState.updating === false) {
        setHasUpdated(false);

        if (otaState.error) {
          navigateTo("/settings/general/update");
          return;
        }

        // This is to prevent the otaState from handling page refreshes after an update
        // We've recently implemented a new general rebooting flow, so we don't need to handle this specific ota-rebooting case
        // However, with old devices, we wont get the `willReboot` message, so we need to keep this for backwards compatibility
        // only for the cloud version with an old device
        if (rebootState?.isRebooting) return;

        const currentUrl = new URL(window.location.href);
        currentUrl.search = "";
        currentUrl.searchParams.set("updateSuccess", "true");
        window.location.href = currentUrl.toString();
      }
    }

    if (resp.method === "willReboot") {
      const action = resp.params as PostRebootAction | undefined;
      const welcome =
        location.pathname === "/welcome/update" &&
        action?.redirectTo === "/settings/general/update";
      setRebootState({
        isRebooting: true,
        postRebootAction: {
          healthCheck: action?.healthCheck || "/device/status",
          redirectTo: welcome ? "/welcome/https" : action?.redirectTo || "/",
        },
      });
      navigateTo("/");
    }

    if (resp.method === "failsafeMode") {
      const { active, reason } = resp.params as { active: boolean; reason: string };
      console.debug("Setting failsafe mode", { active, reason });
      setFailsafeMode(active, reason);
    }

    // The device sends its version and capabilities each time the RPC
    // channel opens.
    if (resp.method === "localVersion") {
      const { appVersion, systemVersion } = resp.params as LocalVersion;
      setAppVersion(appVersion ?? "");
      setSystemVersion(systemVersion);
    }

    if (resp.method === "deviceCapabilities") {
      setCapabilities(resp.params as unknown as string[]);
    }
  }

  const { send } = useJsonRpc(onJsonRpcRequest, { receiveHeldEvents: true });

  useEffect(() => {
    // A new or closed channel may lead to different firmware: gated features
    // stay hidden until this channel's deviceCapabilities event arrives.
    if (rpcDataChannel?.readyState !== "open") {
      setCapabilities(null);
      useMouseStore.getState().setPointerType(null);
    }
  }, [rpcDataChannel?.readyState, setCapabilities]);

  useEffect(() => {
    if (rpcDataChannel?.readyState !== "open") return;
    // A new connection may be a restarted device whose OS Services settings
    // sequence starts over; the settings page reloads through its own RPC.
    resetOsServicesSettings();
    console.log("Requesting video state");
    send("getVideoState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      applyVideoState(resp.result as RpcVideoState);
    });

    send("getApiAccess", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      const access = resp.result as { enabled: boolean; personControl: boolean };
      setPersonControl(access.enabled && access.personControl);
    });

    send("getUsbDevices", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      const devices = resp.result as UsbDeviceConfig;
      syncUsbDevices(devices);
      setUsbSerialConsoleEnabled(devices.serial_console === true);
    });

    send("getUsbPointerType", {}, (resp: JsonRpcResponse) => {
      useMouseStore
        .getState()
        .setPointerType("error" in resp ? null : parsePointerType(resp.result));
    });

    console.log("Requesting network settings");
    send("getNetworkSettings", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      const result = resp.result as { hostname?: string };
      if (result.hostname) {
        setDisplayHostname(result.hostname);
      } else {
        setDisplayHostname(null);
      }
    });
  }, [
    rpcDataChannel?.readyState,
    send,
    applyVideoState,
    resetOsServicesSettings,
    setPersonControl,
    setUsbSerialConsoleEnabled,
  ]);

  // A download the firmware started before this session holds video off;
  // the overlay says why. Only a device with removable storage downloads to
  // it, and the capability arrives after the channel opens.
  const removableStorage = useCapability("removable_storage");
  useEffect(() => {
    if (rpcDataChannel?.readyState !== "open" || !removableStorage) return;
    send("getStorageDownloadState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setStorageDownload(resp.result as StorageDownloadState);
    });
  }, [rpcDataChannel?.readyState, removableStorage, send, setStorageDownload]);

  const [needLedState, setNeedLedState] = useState(true);

  // request keyboard led state from the device
  useEffect(() => {
    if (rpcDataChannel?.readyState !== "open") return;
    if (!needLedState) return;
    console.log("Requesting keyboard led state");

    send("getKeyboardLedState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        console.error("Failed to get keyboard led state", resp.error);
        return;
      } else {
        const ledState = resp.result as KeyboardLedState;
        console.debug("Keyboard led state: ", ledState);
        setKeyboardLedState(ledState);
      }
      setNeedLedState(false);
    });
  }, [rpcDataChannel?.readyState, send, setKeyboardLedState, needLedState]);

  const [needKeyDownState, setNeedKeyDownState] = useState(true);

  // request keyboard key down state from the device
  useEffect(() => {
    if (rpcDataChannel?.readyState !== "open") return;
    if (!needKeyDownState) return;
    console.log("Requesting keys down state");

    send("getKeyDownState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        console.error("Failed to get key down state", resp.error);
      } else {
        const downState = resp.result as KeysDownState;
        console.debug("Keyboard key down state", downState);
        setKeysDownState(downState);
      }
      setNeedKeyDownState(false);
    });
  }, [needKeyDownState, rpcDataChannel?.readyState, send, setKeysDownState]);

  // When the update is successful, we need to refresh the client javascript and show a success modal
  useEffect(() => {
    if (queryParams.get("updateSuccess")) {
      navigateTo("/settings/general/update", { state: { updateSuccess: true } });
    }
  }, [navigateTo, queryParams]);

  // Serial console - still created via useEffect for now
  const [serialConsole, setSerialConsole] = useState<RTCDataChannel | null>(null);

  // One channel per peer connection: a channel from a previous peer is dead
  // after a reconnect, so it is closed and replaced rather than kept.
  const extensions = useCapability("extensions");
  useEffect(() => {
    const channel = extensions ? openDataChannel(peerConnection, "serial") : null;
    setSerialConsole(channel);
    return () => channel?.close();
  }, [peerConnection, extensions]);

  // CDC-ACM console data channel
  const [cdcACMConsole, setCdcACMConsole] = useState<RTCDataChannel | null>(null);

  const usbSerial = useCapability("usb_serial");
  const usbSerialConsoleEnabled = useUiStore(state => state.usbSerialConsoleEnabled);
  const cdcACMWanted = usbSerial && usbSerialConsoleEnabled;
  useEffect(() => {
    const channel = cdcACMWanted ? openDataChannel(peerConnection, "cdcacm") : null;
    setCdcACMConsole(channel);
    return () => channel?.close();
  }, [peerConnection, cdcACMWanted]);

  // KVM terminal data channel, published once open. The previous channel
  // stays in the store until the replacement opens, so the terminal does not
  // unmount during a reconnect; the route teardown clears it.
  const shell = useCapability("shell");
  useEffect(() => {
    const channel = shell ? openDataChannel(peerConnection, "terminal") : null;
    if (!channel) return;
    channel.onclose = () => console.log("terminalDataChannel has closed");
    channel.onerror = (ev: Event) =>
      console.error(`Error on terminalDataChannel '${channel.label}': ${ev.type}`);
    channel.onopen = () => setTerminalChannel(channel);
    return () => channel.close();
  }, [peerConnection, shell, setTerminalChannel]);

  // A guest terminal channel is a shell running on the guest, so it exists
  // only while the panel is shown: hiding the panel ends the shell, and a
  // shell that ends collapses the panel, with the KVM's closing line as a
  // notice. Only a device with OS Services has one.
  const osServices = useCapability("os_services");
  const terminalType = useUiStore(state => state.terminalType);
  const setTerminalType = useUiStore(state => state.setTerminalType);
  const [guestTerminalChannel, setGuestTerminalChannel] = useState<RTCDataChannel | null>(null);
  const guestTerminalBacklog = useRef<(string | ArrayBuffer | Blob)[]>([]);
  useEffect(() => {
    const channel =
      terminalType === "guest" && osServices
        ? openDataChannel(peerConnection, "guest-terminal")
        : null;
    if (!channel) return;
    // Shell output is binary; as array buffers it is written in the order
    // it arrived, which a Blob's asynchronous read would not keep.
    channel.binaryType = "arraybuffer";
    // Output can arrive before the panel's terminal listens (the guest's
    // prompt, or the reason the KVM refused); it is held for the panel.
    guestTerminalBacklog.current = [];
    channel.onmessage = e => guestTerminalBacklog.current.push(e.data);
    channel.onopen = () => setGuestTerminalChannel(channel);
    channel.onerror = (ev: Event) =>
      console.error(`Error on guest terminal channel '${channel.label}': ${ev.type}`);
    // The KVM's last text line before it closes says why the session is
    // over; the panel is gone by then, so it becomes a notice. A close with
    // no line (the KVM refused the terminal for want of memory) gets one too.
    let closingLine: string | null = null;
    channel.addEventListener("message", e => {
      if (typeof e.data !== "string") return;
      const line = /^\r\n\[(.*)\]\r\n$/.exec(e.data);
      if (line) closingLine = line[1];
    });
    channel.onclose = () => {
      if (closingLine === "The shell exited") notifications.success(closingLine);
      else notifications.error(closingLine ?? m.guest_terminal_closed());
      setTerminalType("none");
    };
    return () => {
      // A channel this effect has given up must not report in later.
      channel.onopen = null;
      channel.onmessage = null;
      channel.onclose = null;
      channel.close();
      setGuestTerminalChannel(null);
    };
  }, [terminalType, peerConnection, osServices, setTerminalType]);

  // Register E2E test hooks
  useEffect(() => {
    registerTestHandlers({
      handleKeyPress,
      pauseKeepAlive,
      handleAbsMouseMove: reportAbsMouseEvent,
      handleWheel: reportWheelEvent,
      getKeyboardLedState: () => useHidStore.getState().keyboardLedState,
      getKeysDownState: () => useHidStore.getState().keysDownState,
      getPeerConnectionState: () => useRTCStore.getState().peerConnectionState,
      getRpcHidProtocolVersion: () => rpcHidProtocolVersion,
      getMediaStream: () => useRTCStore.getState().mediaStream,
      getHdmiState: () => useVideoStore.getState().hdmiState,
      getVideoElement: () => useVideoStore.getState().videoElement,
      getKvmTerminal: () => useRTCStore.getState().terminalChannel,
      getRpcDataChannel: () => useRTCStore.getState().rpcDataChannel,
      getPeerConnection: () => useRTCStore.getState().peerConnection,
    });
    return cleanupTestHooks;
  }, [
    handleKeyPress,
    pauseKeepAlive,
    reportAbsMouseEvent,
    reportWheelEvent,
    rpcHidProtocolVersion,
  ]);

  const outlet = useOutlet();
  const onModalClose = useCallback(() => {
    if (location.pathname !== "/other-session") navigateTo("/");

    // Re-disable the focus trap if a terminal is still active, otherwise
    // FocusTrap reclaims focus and the terminal becomes unresponsive.
    const { terminalType } = useUiStore.getState();
    if (terminalType !== "none") {
      setDisableVideoFocusTrap(true);
    }
  }, [navigateTo, location.pathname, setDisableVideoFocusTrap]);

  const videoScreen = useMemo(() => {
    const isOtherSession = location.pathname.includes("other-session");
    if (isOtherSession) return null;

    // Rebooting takes priority over connection status
    if (rebootState?.isRebooting) {
      return (
        <RebootingOverlay
          show={true}
          postRebootAction={rebootState.postRebootAction}
          deviceId={params.id}
        />
      );
    }

    if (isFailsafeMode && failsafeReason) {
      return <FailSafeModeOverlay reason={failsafeReason} />;
    }

    return null;
  }, [
    location.pathname,
    rebootState?.isRebooting,
    rebootState?.postRebootAction,
    params.id,
    isFailsafeMode,
    failsafeReason,
  ]);

  const typingTextField = <TypingField ref={setTypingField} />;

  const account = (
    <NavbarUser
      isLoggedIn={authMode === "password" || !!user}
      userEmail={user?.email}
      picture={user?.picture}
      links={isOnDevice ? [] : [{ title: "Cloud devices", to: "/devices" }]}
    />
  );

  if (location.pathname.startsWith("/welcome/")) {
    return (
      <>
        <title>JetKVM</title>
        <Outlet context={{ setupPeerConnection }} />
      </>
    );
  }

  return (
    <>
      <title>{displayHostname ? `${displayHostname} - JetKVM` : "JetKVM"}</title>
      {!outlet && otaState.updating && (
        <AnimatePresence>
          <motion.div
            className="pointer-events-none fixed inset-0 top-16 z-10 mx-auto flex h-full w-full max-w-xl translate-y-8 items-start justify-center"
            initial={{ opacity: 0, y: -20 }}
            animate={{ opacity: 1, y: 0 }}
            exit={{ opacity: 0, y: -20 }}
            transition={{ duration: 0.3, ease: "easeInOut" }}
          >
            <UpdateInProgressStatusCard />
          </motion.div>
        </AnimatePresence>
      )}
      {!outlet && osServices && <GuestFileTransferStatusCard />}
      {!outlet && osServices && <GuestUpdateStatusCard />}
      <div className="relative h-full">
        <FocusTrap
          paused={
            disableVideoFocusTrap ||
            isPhone ||
            terminalType !== "none" ||
            (statsInSheet && connectionStatsOpen)
          }
          focusTrapOptions={{
            allowOutsideClick: true,
            escapeDeactivates: false,
            fallbackFocus: "#videoFocusTrap",
          }}
        >
          <div className="absolute top-0">
            <button className="absolute top-0" tabIndex={-1} id="videoFocusTrap" />
            {typingTextField}
          </div>
        </FocusTrap>

        <div className="grid h-full select-none">
          <div className="relative flex h-full w-full overflow-hidden">
            {isFailsafeMode && failsafeReason === "native" ? (
              <>
                <FailSafeModeOverlay reason={failsafeReason} />
                <div className="absolute top-3 right-3">{account}</div>
              </>
            ) : (
              <WebRTCVideo
                screen={videoScreen}
                onRetryConnection={setupPeerConnection}
                deviceName={deviceName ?? displayHostname}
                barLead={<NavbarBrand />}
                barTrail={account}
                typingField={typeByCharacter && !isPhone ? typingField : null}
                pasteField={typingField}
              />
            )}
            {statsInSheet ? (
              <Sheet
                open={connectionStatsOpen}
                onClose={() => setConnectionStatsOpen(false)}
                label={m.connection_stats_sidebar()}
              >
                <ConnectionStatsSidebar />
              </Sheet>
            ) : (
              <SidebarContainer open={connectionStatsOpen} />
            )}
          </div>
        </div>
      </div>

      <div
        className="z-50"
        role="form"
        onClick={e => e.stopPropagation()}
        onMouseUp={e => e.stopPropagation()}
        onMouseDown={e => e.stopPropagation()}
        onKeyUp={e => e.stopPropagation()}
        onKeyDown={e => {
          e.stopPropagation();
          if (e.key === "Escape") navigateTo("/");
        }}
      >
        <Modal
          open={outlet !== null}
          onClose={onModalClose}
          placement={/\/settings(\/|$)/.test(location.pathname) ? "fill" : "top"}
        >
          {/* The 'used by other session' modal needs to have access to the connectWebRTC function */}
          <Outlet context={{ setupPeerConnection }} />
        </Modal>
      </div>

      {terminalChannel && (
        <Terminal type="kvm" dataChannel={terminalChannel} title={m.kvm_terminal()} />
      )}

      {guestTerminalChannel && (
        <Terminal
          type="guest"
          dataChannel={guestTerminalChannel}
          backlog={guestTerminalBacklog}
          title={m.guest_terminal()}
        />
      )}

      {serialConsole && (
        <Terminal type="serial" dataChannel={serialConsole} title={m.serial_console()} />
      )}

      {cdcACMConsole && (
        <Terminal
          type="cdcacm"
          dataChannel={cdcACMConsole}
          title={m.extension_usb_serial_console()}
        />
      )}
    </>
  );
}

function SidebarContainer({ open }: { open: boolean }) {
  return (
    <div
      className={cx("flex shrink-0 border-l border-line transition-all duration-500 ease-in-out", {
        "border-x-transparent": !open,
      })}
      style={{ width: open ? "400px" : 0 }}
    >
      <div className="relative w-[400px] shrink-0">
        <AnimatePresence>
          {open && (
            <motion.div
              className="absolute inset-0 flex flex-col"
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              transition={{
                duration: 0.5,
                ease: "easeInOut",
              }}
            >
              <ConnectionStatsSidebar />
            </motion.div>
          )}
        </AnimatePresence>
      </div>
    </div>
  );
}

KvmIdRoute.loader = loader;
