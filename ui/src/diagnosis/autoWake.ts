export interface AutoWakeFacts {
  deviceId: string;
  rpcOpen: boolean;
  peerConnected: boolean;
  paused: boolean;
  hdmiState: string;
}

export function createAutoWake() {
  const decided = new Set<string>();
  return (facts: AutoWakeFacts, wake: () => Promise<boolean>) => {
    const { deviceId } = facts;
    if (
      decided.has(deviceId) ||
      !facts.rpcOpen ||
      !facts.peerConnected ||
      facts.paused ||
      facts.hdmiState === "connecting"
    ) {
      return;
    }
    decided.add(deviceId);
    if (facts.hdmiState !== "no_signal") return;
    void wake().then(sent => {
      if (!sent) decided.delete(deviceId);
    });
  };
}
