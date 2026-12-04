import { lazy, useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Outlet,
  useLoaderData,
  useLocation,
  useNavigate,
  useOutlet,
  useParams,
  useSearchParams,
} from "react-router";
import type { LoaderFunction, LoaderFunctionArgs, Params } from "react-router";
import { useInterval } from "usehooks-ts";
import { FocusTrap } from "focus-trap-react";
import { motion, AnimatePresence } from "framer-motion";

import { cx } from "@/cva.config";
import { CLOUD_API } from "@/ui.config";
import api from "@/api";
import { checkAuth, isInCloud, isOnDevice } from "@/main";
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
  useUiStore,
  useUpdateStore,
  useVideoStore,
  RpcVideoState,
  VideoState,
  useFailsafeModeStore,
  useAgentStore,
  AgentActivity,
  useSettingsStore,
  useCapability,
  useDeviceStore,
} from "@hooks/stores";
import {
  holdRpcEvents,
  JsonRpcRequest,
  JsonRpcResponse,
  RpcMethodNotFound,
  useJsonRpc,
} from "@hooks/useJsonRpc";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import type { VersionInfo as LocalVersion } from "@hooks/useVersion";
import { useHiddenVideoStreamPause } from "@hooks/useHiddenVideoStreamPause";
import WebRTCVideo from "@components/WebRTCVideo";
import DashboardNavbar from "@components/Header";
const ConnectionStatsSidebar = lazy(() => import("@components/sidebar/connectionStats"));
const Terminal = lazy(() => import("@components/Terminal"));
const UpdateInProgressStatusCard = lazy(() => import("@components/UpdateInProgressStatusCard"));
import Modal from "@components/Modal";
import GuestFileTransferStatusCard from "@components/GuestFileTransferStatusCard";
import GuestUpdateStatusCard from "@components/GuestUpdateStatusCard";
import { FailSafeModeOverlay } from "@components/FailSafeModeOverlay";
import { RebootingOverlay } from "@components/VideoOverlay";
import TroubleshootingSidebar from "@components/sidebar/troubleshooting";
import { useDiagnosisEngine } from "@/diagnosis/useDiagnosisEngine";
import { m } from "@localizations/messages.js";
import notifications from "@/notifications";
import { doRpcHidHandshake, useHidRpc } from "@hooks/useHidRpc";
import useKeyboard from "@hooks/useKeyboard";
import { registerTestHandlers, cleanupTestHooks } from "@/test/testHooks";
import { useSignaling } from "@/webrtc/signaling";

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
    sidebarView,
    setSidebarView,
    disableVideoFocusTrap,
    setDisableVideoFocusTrap,
    rebootState,
    setRebootState,
    isEmbedMode,
    setEmbedMode,
  } = useUiStore();
  const [queryParams, setQueryParams] = useSearchParams();
  const hasEmbedParam = queryParams.has("embed");

  // Latch embed mode once from ?embed query param — persists across in-app
  // navigation even if the query param is lost (e.g. opening settings)
  useEffect(() => {
    if (hasEmbedParam && !isEmbedMode) {
      setEmbedMode(true);
    }
  }, [hasEmbedParam, isEmbedMode, setEmbedMode]);

  const settingsHideHeaderBar = useSettingsStore(state => state.hideHeaderBar);
  const settingsHideStatusBar = useSettingsStore(state => state.hideStatusBar);
  const hideHeaderBar = isEmbedMode || settingsHideHeaderBar;
  const hideStatusBar = isEmbedMode || settingsHideStatusBar;

  const {
    peerConnection,
    setPeerConnection,
    peerConnectionState,
    setMediaStream,
    bumpMediaStreamTrackVersion,
    setRpcDataChannel,
    isTurnServerInUse,
    setTurnServerInUse,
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

  const navigate = useNavigate();
  const { otaState, setOtaState, setModalView } = useUpdateStore();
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
      pc.addTransceiver("audio", { direction: "recvonly" });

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

      const rpcHidChannel = pc.createDataChannel("hidrpc");
      rpcHidChannel.binaryType = "arraybuffer";
      rpcHidChannel.onclose = () => console.log("rpcHidChannel has closed");
      rpcHidChannel.onerror = (ev: Event) =>
        console.error(`Error on rpcHidChannel '${rpcHidChannel.label}': ${ev.type}`);
      rpcHidChannel.onopen = () => {
        setRpcHidChannel(rpcHidChannel);
      };
      doRpcHidHandshake(rpcHidChannel, setRpcHidProtocolVersion);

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

  useDiagnosisEngine({
    deviceId: params.id,
    socketOpen,
    paused: location.pathname.includes("other-session"),
  });

  // Cleanup effect
  const { clearInboundRtpStats, clearCandidatePairStats } = useRTCStore();

  // For some reason, we have to have this unmount separate from the cleanup effect above
  useEffect(() => {
    return () => {
      clearInboundRtpStats();
      clearCandidatePairStats();
      setSidebarView(null);
      setPeerConnection(null);
      setRpcDataChannel(null);
      setRpcHidChannel(null);
      setRpcHidUnreliableChannel(null);
      setRpcHidUnreliableNonOrderedChannel(null);
      setRpcHidProtocolVersion(null);
      setTerminalChannel(null);
      setCapabilities(null);
    };
  }, [
    clearCandidatePairStats,
    clearInboundRtpStats,
    setPeerConnection,
    setSidebarView,
    setRpcDataChannel,
    setRpcHidChannel,
    setRpcHidUnreliableChannel,
    setRpcHidUnreliableNonOrderedChannel,
    setRpcHidProtocolVersion,
    setTerminalChannel,
    setCapabilities,
  ]);

  // TURN server usage detection
  useEffect(() => {
    if (peerConnectionState !== "connected") return;
    const { localCandidateStats, remoteCandidateStats } = useRTCStore.getState();

    const lastLocalStat = Array.from(localCandidateStats).pop();
    if (!lastLocalStat?.length) return;
    const localCandidateIsUsingTurn = lastLocalStat[1].candidateType === "relay"; // [0] is the timestamp, which we don't care about here

    const lastRemoteStat = Array.from(remoteCandidateStats).pop();
    if (!lastRemoteStat?.length) return;
    const remoteCandidateIsUsingTurn = lastRemoteStat[1].candidateType === "relay"; // [0] is the timestamp, which we don't care about here

    setTurnServerInUse(localCandidateIsUsingTurn || remoteCandidateIsUsingTurn);
  }, [peerConnectionState, setTurnServerInUse]);

  // TURN server usage reporting
  const lastBytesReceived = useRef<number>(0);
  const lastBytesSent = useRef<number>(0);

  useInterval(() => {
    // Don't report usage if we're not using the turn server
    if (!isTurnServerInUse) return;
    const { candidatePairStats } = useRTCStore.getState();

    const lastCandidatePair = Array.from(candidatePairStats).pop();
    const report = lastCandidatePair?.[1];
    if (!report) return;

    let bytesReceivedDelta = 0;
    let bytesSentDelta = 0;

    if (report.bytesReceived) {
      bytesReceivedDelta = report.bytesReceived - lastBytesReceived.current;
      lastBytesReceived.current = report.bytesReceived;
    }

    if (report.bytesSent) {
      bytesSentDelta = report.bytesSent - lastBytesSent.current;
      lastBytesSent.current = report.bytesSent;
    }

    // Fire and forget
    api
      .POST(`${CLOUD_API}/webrtc/turn_activity`, {
        bytesReceived: bytesReceivedDelta,
        bytesSent: bytesSentDelta,
      })
      .catch(() => {
        // we don't care about errors here, but we don't want unhandled promise rejections
      });
  }, 10000);

  const { setNetworkState } = useNetworkStateStore();
  const { applyVideoState, setOsServicesSettings, resetOsServicesSettings } = useVideoStore();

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
  const { keyboardLedState, setKeyboardLedState, keysDownState, setKeysDownState, setUsbState } =
    useHidStore();
  const setHidRpcDisabled = useRTCStore(state => state.setHidRpcDisabled);
  const { setFailsafeMode } = useFailsafeModeStore();
  const applyAgentActivity = useAgentStore(state => state.applyActivity);
  const setPersonControl = useAgentStore(state => state.setPersonControl);

  // Keyboard handler for E2E tests
  const { handleKeyPress, pauseKeepAlive } = useKeyboard();

  // Mouse handler for E2E tests
  const { reportAbsMouseEvent, reportWheelEvent, rpcHidReady } = useHidRpc();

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
          setModalView("error");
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
      setRebootState({
        isRebooting: true,
        postRebootAction: {
          healthCheck: action?.healthCheck || "/device/status",
          redirectTo: action?.redirectTo || "/",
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
    if (rpcDataChannel?.readyState !== "open") setCapabilities(null);
  }, [rpcDataChannel?.readyState, setCapabilities]);

  // Mouse movement handler for E2E tests (needs send from useJsonRpc)
  const handleAbsMouseMove = useCallback(
    (x: number, y: number, buttons: number) => {
      if (rpcHidReady) {
        reportAbsMouseEvent(x, y, buttons);
      } else {
        send("absMouseReport", { x, y, buttons });
      }
    },
    [reportAbsMouseEvent, rpcHidReady, send],
  );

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
  }, [rpcDataChannel?.readyState, send, setKeyboardLedState, keyboardLedState, needLedState]);

  const [needKeyDownState, setNeedKeyDownState] = useState(true);

  // request keyboard key down state from the device
  useEffect(() => {
    if (rpcDataChannel?.readyState !== "open") return;
    if (!needKeyDownState) return;
    console.log("Requesting keys down state");

    send("getKeyDownState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        // -32601 means the method is not supported
        if (resp.error.code === RpcMethodNotFound) {
          // if we don't support key down state, we know key press is also not available
          console.warn("Failed to get key down state, switching to old-school", resp.error);
          setHidRpcDisabled(true);
        } else {
          console.error("Failed to get key down state", resp.error);
        }
      } else {
        const downState = resp.result as KeysDownState;
        console.debug("Keyboard key down state", downState);
        setKeysDownState(downState);
      }
      setNeedKeyDownState(false);
    });
  }, [
    keysDownState,
    needKeyDownState,
    rpcDataChannel?.readyState,
    send,
    setKeysDownState,
    setHidRpcDisabled,
  ]);

  // When the update is successful, we need to refresh the client javascript and show a success modal
  useEffect(() => {
    if (queryParams.get("updateSuccess")) {
      navigateTo("/settings/general/update", { state: { updateSuccess: true } });
    }
  }, [navigate, navigateTo, queryParams, setModalView, setQueryParams]);

  // Serial console - still created via useEffect for now
  const [serialConsole, setSerialConsole] = useState<RTCDataChannel | null>(null);

  // One channel per peer connection: a channel from a previous peer is dead
  // after a reconnect, so it is closed and replaced rather than kept.
  const extensions = useCapability("extensions");
  useEffect(() => {
    const channel =
      peerConnection && extensions ? peerConnection.createDataChannel("serial") : null;
    setSerialConsole(channel);
    return () => channel?.close();
  }, [peerConnection, extensions]);

  // CDC-ACM console data channel
  const [cdcACMConsole, setCdcACMConsole] = useState<RTCDataChannel | null>(null);

  const usbSerial = useCapability("usb_serial");
  const usbSerialConsoleEnabled = useUiStore(state => state.usbSerialConsoleEnabled);
  const cdcACMWanted = usbSerial && usbSerialConsoleEnabled;
  useEffect(() => {
    const channel =
      peerConnection && cdcACMWanted ? peerConnection.createDataChannel("cdcacm") : null;
    setCdcACMConsole(channel);
    return () => channel?.close();
  }, [peerConnection, cdcACMWanted]);

  // KVM terminal data channel, published once open. The previous channel
  // stays in the store until the replacement opens, so the terminal does not
  // unmount during a reconnect; the route teardown clears it.
  const shell = useCapability("shell");
  useEffect(() => {
    if (!peerConnection || !shell) return;
    const channel = peerConnection.createDataChannel("terminal");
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
    if (terminalType !== "guest" || !peerConnection || !osServices) return;
    const channel = peerConnection.createDataChannel("guest-terminal");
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
      handleAbsMouseMove,
      handleWheel: reportWheelEvent,
      getKeyboardLedState: () => useHidStore.getState().keyboardLedState,
      getKeysDownState: () => useHidStore.getState().keysDownState,
      getPeerConnectionState: () => useRTCStore.getState().peerConnectionState,
      getRpcHidProtocolVersion: () => useRTCStore.getState().rpcHidProtocolVersion,
      getMediaStream: () => useRTCStore.getState().mediaStream,
      getHdmiState: () => useVideoStore.getState().hdmiState,
      getVideoElement: () => useVideoStore.getState().videoElement,
      getKvmTerminal: () => useRTCStore.getState().terminalChannel,
      getRpcDataChannel: () => useRTCStore.getState().rpcDataChannel,
      getPeerConnection: () => useRTCStore.getState().peerConnection,
    });
    return cleanupTestHooks;
  }, [handleKeyPress, pauseKeepAlive, handleAbsMouseMove, reportWheelEvent]);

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

  const { isFailsafeMode, reason: failsafeReason } = useFailsafeModeStore();

  const ConnectionStatusElement = useMemo(() => {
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

  return (
    <>
      <title>{displayHostname ? `${displayHostname} - JetKVM` : "JetKVM"}</title>
      {!isEmbedMode && !outlet && otaState.updating && (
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
      {!isEmbedMode && !outlet && osServices && <GuestFileTransferStatusCard />}
      {!isEmbedMode && !outlet && osServices && <GuestUpdateStatusCard />}
      <div className="relative h-full">
        {!hideHeaderBar && (
          <FocusTrap
            paused={disableVideoFocusTrap}
            focusTrapOptions={{
              allowOutsideClick: true,
              escapeDeactivates: false,
              fallbackFocus: "#videoFocusTrap",
            }}
          >
            <div className="absolute top-0">
              <button className="absolute top-0" tabIndex={-1} id="videoFocusTrap" />
            </div>
          </FocusTrap>
        )}

        <div
          className={cx("grid h-full select-none", {
            "grid-rows-(--grid-headerBody)": !hideHeaderBar,
          })}
        >
          {!hideHeaderBar && (
            <DashboardNavbar
              primaryLinks={isOnDevice ? [] : [{ title: "Cloud Devices", to: "/devices" }]}
              showConnectionStatus={true}
              isLoggedIn={authMode === "password" || !!user}
              userEmail={user?.email}
              picture={user?.picture}
              kvmName={deviceName ?? m.jetkvm_device()}
              hostname={displayHostname}
            />
          )}

          <div className="relative flex h-full w-full overflow-hidden">
            {isFailsafeMode && failsafeReason === "native" ? null : (
              <WebRTCVideo
                hasConnectionIssues={!!ConnectionStatusElement}
                onRetryConnection={setupPeerConnection}
                hideStatusBar={hideStatusBar}
              />
            )}
            <div
              style={{ animationDuration: "500ms" }}
              className="pointer-events-none absolute inset-0 flex animate-slideUpFade items-center justify-center p-4"
            >
              <div className="relative h-full max-h-[720px] w-full max-w-7xl rounded-md">
                {isFailsafeMode && failsafeReason ? (
                  <FailSafeModeOverlay reason={failsafeReason} />
                ) : (
                  !!ConnectionStatusElement && ConnectionStatusElement
                )}
              </div>
            </div>
            <SidebarContainer sidebarView={sidebarView} />
          </div>
        </div>
      </div>

      {import.meta.env.DEV && (
        <button
          type="button"
          onClick={() =>
            setSidebarView(sidebarView === "troubleshooting" ? null : "troubleshooting")
          }
          className="fixed right-3 bottom-14 z-40 rounded-sm border border-slate-800/30 bg-white px-2 py-1 text-xs font-semibold text-black shadow-sm dark:border-slate-300/20 dark:bg-slate-800 dark:text-white"
        >
          Troubleshooting
        </button>
      )}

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
        <Modal open={outlet !== null} onClose={onModalClose}>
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
        <Terminal type="cdcacm" dataChannel={cdcACMConsole} title="USB Serial Console" />
      )}
    </>
  );
}

interface SidebarContainerProps {
  readonly sidebarView: string | null;
}

function SidebarContainer(props: SidebarContainerProps) {
  const { sidebarView } = props;
  return (
    <div
      className={cx(
        "flex shrink-0 border-l border-l-slate-800/20 transition-all duration-500 ease-in-out dark:border-l-slate-300/20",
        { "border-x-transparent": !sidebarView },
      )}
      style={{ width: sidebarView ? "493px" : 0 }}
    >
      <div className="relative w-[493px] shrink-0">
        <AnimatePresence>
          {sidebarView === "connection-stats" && (
            <motion.div
              className="absolute inset-0"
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
          {import.meta.env.DEV && sidebarView === "troubleshooting" && (
            <motion.div
              className="absolute inset-0"
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              transition={{
                duration: 0.5,
                ease: "easeInOut",
              }}
            >
              <TroubleshootingSidebar />
            </motion.div>
          )}
        </AnimatePresence>
      </div>
    </div>
  );
}

KvmIdRoute.loader = loader;
