import { useCallback, useEffect, useRef, useState } from "react";
import { useLocation } from "react-router";
import pkg from "react-use-websocket";

import { localLoginPath, sessionExpiredLoginPath } from "@/api";
import { useDiagnosisStore } from "@/diagnosis/store";
import { isOnDevice } from "@/main";
import { CLOUD_API } from "@/ui.config";
import { isLinuxDesktop } from "@/utils";
import { useRTCStore, useUiStore } from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";

import { measurePlayoutMaxMs } from "../playoutDelay";
import { leaveForDeviceVersion } from "./deviceVersion";
import type { SignalingHook } from "./types";

// React Router matches the route with a trailing slash and in any case.
const isOtherSessionPath = (path: string) => /\/other-session\/?$/i.test(path);

function unwrapCjsDefault(exports: typeof pkg | { default: typeof pkg }) {
  return typeof exports === "function" ? exports : exports.default;
}

const useWebSocket = unwrapCjsDefault(pkg);

const deviceCodecs = {
  video: ["video/H264", "video/H265"],
  audio: ["audio/G722", "audio/PCMU"],
};

/**
 * Offers only the codecs that the device sends. The device takes 60 ms longer
 * to answer when the offer has all codecs of the browser. On Linux the offer
 * has no H.265: see jetkvm/kvm#1413.
 */
function offerDeviceCodecs(pc: RTCPeerConnection) {
  for (const transceiver of pc.getTransceivers()) {
    const kind = transceiver.receiver.track.kind as keyof typeof deviceCodecs;
    const codecs = (RTCRtpReceiver.getCapabilities?.(kind)?.codecs ?? []).filter(
      ({ mimeType, sdpFmtpLine }) =>
        deviceCodecs[kind].includes(mimeType) &&
        !(mimeType === "video/H265" && isLinuxDesktop()) &&
        !(mimeType === "video/H264" && !sdpFmtpLine?.includes("packetization-mode=1")),
    );
    if (codecs.length === 0) continue;
    try {
      transceiver.setCodecPreferences(codecs);
    } catch (e) {
      console.warn("[setupPeerConnection] setCodecPreferences failed", e);
    }
  }
}

const reconnectInterval = (attempt: number) => {
  // Exponential backoff with a max of 10 seconds between attempts
  return Math.min(500 * 2 ** attempt, 10000);
};

/**
 * JetKVM's stock signaling: the browser is the offerer and talks to the
 * device (directly, or relayed by the cloud) over a WebSocket at
 * `/webrtc/signaling/client`. The device announces itself with a
 * `device-metadata` message, after which the browser sends its offer and
 * trickles ICE candidates over the same socket.
 */
export const useWebSocketSignaling: SignalingHook = ({
  deviceId,
  iceServers,
  onPeerConnection,
}) => {
  const { setPeerConnection, peerConnectionState, setPeerConnectionState, setMediaStream } =
    useRTCStore();
  const setRebootState = useUiStore(state => state.setRebootState);

  // A device can report a takeover on the signaling socket: an
  // "other-session-connected" message, or close code 4001 when the message is
  // not read. The session may have no RPC channel open yet, so the RPC
  // otherSessionConnected event cannot be relied on. The socket then stays
  // closed until the user selects Use Here; reconnecting on its own would take
  // the session back from the other tab.
  // The same holds on the other-session page itself, also after a refresh.
  const location = useLocation();
  const { navigateTo } = useDeviceUiNavigation();
  const [sessionSuperseded, setSessionSuperseded] = useState(() =>
    isOtherSessionPath(location.pathname),
  );
  const sessionSupersededRef = useRef(sessionSuperseded);

  // The peer this hook set up last. A peer that is no longer it has been
  // retired: its pending callbacks (a late offer, a queued ICE candidate, a
  // connection poll) must not reach the signaling socket or the store, which
  // now belong to its replacement.
  const activePeerRef = useRef<RTCPeerConnection | null>(null);
  // The device trickles its candidates on its own goroutine and can send one
  // before its answer. The browser rejects a candidate while the peer has no
  // remote description, so the active peer's early candidates wait here.
  const heldCandidatesRef = useRef<RTCIceCandidateInit[]>([]);
  const deviceMetadataRef = useRef(0);
  const endVersionCheck = useCallback(() => {
    deviceMetadataRef.current++;
  }, []);
  const setupPeerConnectionRef = useRef<(() => void) | null>(null);
  const connectionPollRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const isCurrentPeer = useCallback(
    (pc: RTCPeerConnection) =>
      activePeerRef.current === pc &&
      pc.connectionState !== "closed" &&
      !sessionSupersededRef.current,
    [],
  );
  // Publishes `state` for the retired peer: "connecting" while the signaling
  // socket reconnects, so the page shows progress instead of a failure.
  const retirePeer = useCallback(
    (state: RTCPeerConnectionState = "closed") => {
      const pc = activePeerRef.current;
      // Invalidate ownership before close or any pending asynchronous callback.
      activePeerRef.current = null;
      heldCandidatesRef.current = [];
      if (connectionPollRef.current !== null) {
        clearInterval(connectionPollRef.current);
        connectionPollRef.current = null;
      }
      if (pc) {
        pc.onnegotiationneeded = null;
        pc.onicecandidate = null;
        pc.onicegatheringstatechange = null;
        pc.onconnectionstatechange = null;
        pc.close();
      }
      setPeerConnection(null);
      setPeerConnectionState(state);
      setMediaStream(null);
    },
    [setMediaStream, setPeerConnection, setPeerConnectionState],
  );

  const stopForOtherSession = useCallback(() => {
    sessionSupersededRef.current = true;
    setSessionSuperseded(true);
    retirePeer();
    navigateTo("/other-session");
  }, [navigateTo, retirePeer]);

  // The RPC otherSessionConnected event only navigates to that page.
  useEffect(() => {
    if (!isOtherSessionPath(location.pathname)) return;
    sessionSupersededRef.current = true;
    setSessionSuperseded(true);
    retirePeer();
    // The other session owns any reboot now. Use Here remounts the rebooting
    // overlay on a live peer, where it would wait for a disconnect that never
    // comes.
    setRebootState({ isRebooting: false, postRebootAction: null });
  }, [location.pathname, retirePeer, setRebootState]);

  const cleanupAndStopReconnecting = useCallback(
    function cleanupAndStopReconnecting() {
      console.log("Closing peer connection");
      retirePeer();
    },
    [retirePeer],
  );

  const addRemoteCandidate = useCallback(
    (pc: RTCPeerConnection, candidate: RTCIceCandidateInit) => {
      void pc.addIceCandidate(candidate).catch(error => {
        if (isCurrentPeer(pc)) {
          console.warn("[Websocket] Failed to add ICE candidate", error);
        }
      });
    },
    [isCurrentPeer],
  );

  const setRemoteSessionDescription = useCallback(
    async function setRemoteSessionDescription(
      pc: RTCPeerConnection,
      remoteDescription: RTCSessionDescriptionInit,
    ) {
      try {
        await pc.setRemoteDescription(new RTCSessionDescription(remoteDescription));
        if (!isCurrentPeer(pc)) return;
        const held = heldCandidatesRef.current;
        heldCandidatesRef.current = [];
        for (const candidate of held) addRemoteCandidate(pc, candidate);
        useDiagnosisStore.getState().setAnswerState("accepted");
        useDiagnosisStore.getState().addKvmCandidates((remoteDescription.sdp ?? "").split("\n"));
        console.log(
          "[setRemoteSessionDescription] Remote description set successfully to: " +
            remoteDescription.sdp,
        );
      } catch (error) {
        // A peer closed while this was pending has been replaced; the
        // rejection must not stop reconnecting for its replacement.
        if (!isCurrentPeer(pc)) return;
        console.error("[setRemoteSessionDescription] Failed to set remote description:", error);
        useDiagnosisStore.getState().setAnswerState("rejected");
        cleanupAndStopReconnecting();
        return;
      }

      if (!isCurrentPeer(pc)) return;
      if (connectionPollRef.current !== null) clearInterval(connectionPollRef.current);

      // Replace the interval-based check with a more reliable approach
      let attempts = 0;
      const checkInterval = setInterval(() => {
        // The peer this poll belongs to may have been closed and replaced
        // before its SCTP timeout expired. A retired peer must not mark the
        // replacement connection as failed, and neither must a superseded
        // session.
        if (!isCurrentPeer(pc)) {
          clearInterval(checkInterval);
          return;
        }
        attempts++;

        // When vivaldi has disabled "Broadcast IP for Best WebRTC Performance", this never connects
        if (pc.sctp?.state === "connected") {
          console.log("[setRemoteSessionDescription] Remote description set");
          clearInterval(checkInterval);
        } else if (attempts >= 10) {
          console.warn(
            "[setRemoteSessionDescription] Failed to establish connection after 10 attempts",
            {
              connectionState: pc.connectionState,
              iceConnectionState: pc.iceConnectionState,
            },
          );
          cleanupAndStopReconnecting();
          clearInterval(checkInterval);
        } else {
          console.log("[setRemoteSessionDescription] Waiting for connection, state:", {
            connectionState: pc.connectionState,
            iceConnectionState: pc.iceConnectionState,
          });
        }
      }, 1000);
      connectionPollRef.current = checkInterval;
    },
    [addRemoteCandidate, cleanupAndStopReconnecting, isCurrentPeer],
  );

  const ignoreOffer = useRef(false);
  const isSettingRemoteAnswerPending = useRef(false);
  const makingOffer = useRef(false);
  const reconnectAttemptsRef = useRef(2000);
  const authCheckRef = useRef<AbortController | null>(null);
  useEffect(() => () => authCheckRef.current?.abort(), []);

  const checkLocalSession = useCallback(async () => {
    // Browsers hide the HTTP status of a failed WebSocket handshake. Probe
    // the local HTTP API so an expired login does not look like an ICE failure.
    if (!isOnDevice || authCheckRef.current) return;
    const controller = new AbortController();
    authCheckRef.current = controller;
    const timeout = setTimeout(() => controller.abort(), 5000);
    try {
      const response = await fetch("/device", {
        cache: "no-store",
        signal: controller.signal,
      });
      if (response.status === 421 && !controller.signal.aborted) {
        window.location.reload();
      } else if (response.status === 401 && !controller.signal.aborted) {
        window.location.assign(await localLoginPath(response));
      }
    } catch {
      // A reboot or network interruption should keep the normal retry path.
    } finally {
      clearTimeout(timeout);
      if (authCheckRef.current === controller) authCheckRef.current = null;
    }
  }, []);

  const networkReconnectNotBefore = useRef(0);
  // Stop retrying on takeover, login expiry, or loss of the current hostname.
  const willReconnect = (event: CloseEvent) =>
    !sessionSupersededRef.current && ![4001, 4003, 4421].includes(event.code);

  const wsProtocol = window.location.protocol === "https:" ? "wss:" : "ws:";

  const { sendMessage, getWebSocket, readyState } = useWebSocket(
    isOnDevice
      ? `${wsProtocol}//${window.location.host}/webrtc/signaling/client`
      : `${CLOUD_API.replace("http", "ws")}/webrtc/signaling/client?id=${deviceId}`,
    {
      heartbeat: true,
      retryOnError: true,
      reconnectAttempts: reconnectAttemptsRef.current,
      reconnectInterval: (attempt: number) =>
        Math.max(reconnectInterval(attempt), networkReconnectNotBefore.current - Date.now()),
      onReconnectStop: (numAttempts: number) => {
        console.debug("Reconnect stopped after ", numAttempts, "attempts");
        cleanupAndStopReconnecting();
      },

      shouldReconnect(event: WebSocketEventMap["close"]) {
        console.debug("[Websocket] shouldReconnect", event);
        return willReconnect(event);
      },

      onClose(event: WebSocketEventMap["close"]) {
        console.debug("[Websocket] onClose", event);
        endVersionCheck();
        retirePeer(willReconnect(event) ? "connecting" : "closed");
        if (event.code === 4421) {
          // A page request shows the device's instructions for an unknown host.
          window.location.reload();
          return;
        }
        if (event.code === 4003) {
          window.location.assign(sessionExpiredLoginPath);
          return;
        }
        if (event.code === 4001) stopForOtherSession();
        void checkLocalSession();
        // The next signaling socket obtains metadata and owns a fresh peer.
      },

      onError(event: WebSocketEventMap["error"]) {
        console.error("[Websocket] onError", event);
        // We don't want to close everything down, we wait for the reconnect to stop instead
      },

      onOpen() {
        console.debug("[Websocket] onOpen");
        authCheckRef.current?.abort();
        authCheckRef.current = null;
        // A reboot is not cleared here. After 'willReboot' the rebooting
        // overlay polls the device's health check and redirects once it
        // answers; that page load ends the reboot state. The socket can
        // reopen before that poll, when a heartbeat reaches the restarted
        // device, and clearing the state then removed the overlay together
        // with its redirect.
      },

      onMessage(event: WebSocketEventMap["message"]) {
        const message = event;
        if (message.data === "pong") return;

        // After open, the other side sends a `device-metadata` message once the
        // device is reachable. That is our cue to create the peer and offer;
        // the answer and ICE candidates then arrive over the same socket.
        const parsedMessage = JSON.parse(message.data);

        if (parsedMessage.type === "other-session-connected") {
          stopForOtherSession();
          return;
        }
        if (sessionSupersededRef.current) return;

        if (parsedMessage.type === "device-metadata") {
          const { deviceVersion } = parsedMessage.data;
          console.debug("[Websocket] Received device-metadata message");
          console.debug("[Websocket] Device version", deviceVersion);

          const isRebooting = () => !!useUiStore.getState().rebootState?.isRebooting;
          if (isRebooting()) {
            setupPeerConnection();
            return;
          }
          const metadata = ++deviceMetadataRef.current;
          const peerBefore = activePeerRef.current;
          const isCurrent = () =>
            deviceMetadataRef.current === metadata && !sessionSupersededRef.current;
          void leaveForDeviceVersion(deviceVersion, () => isCurrent() && !isRebooting()).then(
            leaving => {
              const peer = activePeerRef.current;
              if (!leaving && isCurrent() && (!peer || peer === peerBefore)) {
                setupPeerConnectionRef.current?.();
              }
            },
          );
          return;
        }

        const peerConnection = activePeerRef.current;
        if (!peerConnection || !isCurrentPeer(peerConnection)) return;

        if (parsedMessage.type === "answer") {
          console.debug("[Websocket] Received answer");
          const readyForOffer =
            // If we're making an offer, we don't want to accept an answer
            !makingOffer.current &&
            // If the peer connection is stable or we're setting the remote answer pending, we're ready for an offer
            (peerConnection?.signalingState === "stable" || isSettingRemoteAnswerPending.current);

          // If we're not ready for an offer, we don't want to accept an offer
          ignoreOffer.current = parsedMessage.type === "offer" && !readyForOffer;
          if (ignoreOffer.current) return;

          // Set so we don't accept an answer while we're setting the remote description
          isSettingRemoteAnswerPending.current = parsedMessage.type === "answer";
          console.debug(
            "[Websocket] Setting remote answer pending",
            isSettingRemoteAnswerPending.current,
          );

          const sd = atob(parsedMessage.data);
          const remoteSessionDescription = JSON.parse(sd);

          setRemoteSessionDescription(
            peerConnection,
            new RTCSessionDescription(remoteSessionDescription),
          );

          // Reset the remote answer pending flag
          isSettingRemoteAnswerPending.current = false;
        } else if (parsedMessage.type === "new-ice-candidate") {
          console.debug("[Websocket] Received new-ice-candidate");
          const candidate = parsedMessage.data;
          useDiagnosisStore.getState().addKvmCandidates([candidate?.candidate ?? ""]);
          if (peerConnection.remoteDescription) {
            addRemoteCandidate(peerConnection, candidate);
          } else {
            heldCandidatesRef.current.push(candidate);
          }
        }
      },
    },
    !sessionSuperseded,
  );

  // A settings page that changes the device's network (e.g. its Wi-Fi) sends
  // this event. The socket closes while the device can still acknowledge, and
  // the reconnect waits 3 s so the device's delayed network restart begins
  // before a replacement connection opens.
  useEffect(() => {
    if (!isOnDevice) return;
    const reconnect = () => {
      if (sessionSupersededRef.current) return;
      networkReconnectNotBefore.current = Date.now() + 3000;
      getWebSocket()?.close(4000, "Network settings changed");
    };
    window.addEventListener("jetkvm-network-reconnect", reconnect);
    return () => window.removeEventListener("jetkvm-network-reconnect", reconnect);
  }, [getWebSocket]);

  const sendWebRTCSignal = useCallback(
    (type: string, data: unknown) => {
      // Second argument tells the library not to queue the message, and send it once the connection is established again.
      // We have event handlers that handle the connection set up, so we don't need to queue the message.
      sendMessage(JSON.stringify({ type, data }), false);
    },
    [sendMessage],
  );

  const setupPeerConnection = useCallback(async () => {
    console.debug("[setupPeerConnection] Setting up peer connection");
    if (sessionSupersededRef.current) return;
    retirePeer();
    useDiagnosisStore.getState().sessionStarted();
    makingOffer.current = false;

    // Drop the previous PC's MediaStream — its tracks are ended and
    // would sit ahead of the new live tracks, breaking playback.
    setMediaStream(null);

    let pc: RTCPeerConnection;
    try {
      console.debug("[setupPeerConnection] Creating peer connection");
      pc = new RTCPeerConnection({
        ...(iceServers ? { iceServers } : {}),
      });

      setPeerConnectionState(pc.connectionState);
      console.debug("[setupPeerConnection] Peer connection created", pc);
    } catch (e) {
      console.error(`[setupPeerConnection] Error creating peer connection: ${String(e)}`);
      cleanupAndStopReconnecting();
      return;
    }
    activePeerRef.current = pc;
    const playoutMaxMs = measurePlayoutMaxMs();

    // Set up event listeners and data channels
    pc.onconnectionstatechange = () => {
      if (!isCurrentPeer(pc)) return;
      console.debug("[setupPeerConnection] Connection state changed", pc.connectionState);
      setPeerConnectionState(pc.connectionState);
    };

    pc.onnegotiationneeded = async () => {
      if (!isCurrentPeer(pc)) return;
      try {
        console.debug("[setupPeerConnection] Creating offer");
        makingOffer.current = true;

        offerDeviceCodecs(pc);

        const [offer, videoPlayoutMaxMs] = await Promise.all([pc.createOffer(), playoutMaxMs]);
        if (!isCurrentPeer(pc)) return;
        await pc.setLocalDescription(offer);
        if (!isCurrentPeer(pc)) return;
        const sd = btoa(JSON.stringify(pc.localDescription));
        sendWebRTCSignal("offer", { sd, videoPlayoutMaxMs });
      } catch (e) {
        if (!isCurrentPeer(pc)) return;
        console.error(
          `[setupPeerConnection] Error creating offer: ${String(e)}`,
          new Date().toISOString(),
        );
        cleanupAndStopReconnecting();
      } finally {
        if (isCurrentPeer(pc)) makingOffer.current = false;
      }
    };

    pc.onicecandidate = ({ candidate }) => {
      if (!isCurrentPeer(pc)) return;
      if (!candidate) return;
      if (candidate.candidate === "") return;
      sendWebRTCSignal("new-ice-candidate", candidate);
    };

    pc.onicegatheringstatechange = () => {
      if (!isCurrentPeer(pc)) return;
      if (pc.iceGatheringState === "complete") {
        console.debug("ICE Gathering completed");
      } else if (pc.iceGatheringState === "gathering") {
        console.debug("ICE Gathering Started");
      }
    };

    onPeerConnection(pc);

    setPeerConnection(pc);
  }, [
    cleanupAndStopReconnecting,
    isCurrentPeer,
    retirePeer,
    iceServers,
    onPeerConnection,
    sendWebRTCSignal,
    setMediaStream,
    setPeerConnection,
    setPeerConnectionState,
  ]);

  useEffect(() => {
    if (peerConnectionState === "failed") {
      console.warn("Connection failed, closing peer connection");
      cleanupAndStopReconnecting();
    }
  }, [peerConnectionState, cleanupAndStopReconnecting]);

  setupPeerConnectionRef.current = setupPeerConnection;

  useEffect(() => {
    return () => {
      endVersionCheck();
      retirePeer();
    };
  }, [endVersionCheck, retirePeer]);

  // Use Here: after a takeover on the signaling socket, reopening the socket
  // brings new device metadata, which sets up a fresh peer.
  const connect = useCallback(async () => {
    if (sessionSupersededRef.current) {
      sessionSupersededRef.current = false;
      setSessionSuperseded(false);
      setPeerConnectionState("new");
      return;
    }
    await setupPeerConnection();
  }, [setupPeerConnection, setPeerConnectionState]);

  return { connect, socketOpen: readyState === WebSocket.OPEN };
};
