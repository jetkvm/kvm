export interface AutoWakeFacts {
  rpcOpen: boolean;
  peerConnected: boolean;
  hdmiState: string;
}

export function createAutoWake() {
  let decided = false;
  return (facts: AutoWakeFacts, wake: () => void) => {
    if (decided || !facts.rpcOpen || !facts.peerConnected || facts.hdmiState === "connecting") {
      return;
    }
    decided = true;
    if (facts.hdmiState === "no_signal") wake();
  };
}
