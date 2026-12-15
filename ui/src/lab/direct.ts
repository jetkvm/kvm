import { useRTCStore } from "@hooks/stores";
import { holdRpcEvents } from "@hooks/useJsonRpc";

import type { LabDevice } from "./device/device";

export function connectDirect(device: LabDevice, onEvent?: (event: Event) => void) {
  const { channel, open } = device.directChannel();
  if (onEvent) channel.addEventListener("message", onEvent);
  else holdRpcEvents(channel);
  const connect = () => {
    const { rpcDataChannel, peerConnectionState } = useRTCStore.getState();
    if (rpcDataChannel === channel && peerConnectionState === "connected") return;
    useRTCStore.setState({ rpcDataChannel: channel, peerConnectionState: "connected" });
  };
  connect();
  const stop = useRTCStore.subscribe(connect);
  open();
  return () => {
    stop();
    channel.close();
    useRTCStore.getState().setRpcDataChannel(null);
    useRTCStore.getState().setPeerConnectionState("closed");
  };
}

let direct = false;

export function connectDirectWithoutWebRTC(device: LabDevice) {
  if (direct || device.isDown() || device.state.webrtcBlocked) return;
  if (useRTCStore.getState().rpcDataChannel) return;
  direct = true;
  connectDirect(device);
}
