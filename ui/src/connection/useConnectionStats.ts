import { useEffect } from "react";

import { useRTCStore } from "@hooks/stores";

import { POLL_MS, readSample } from "./quality";
import { useConnectionStatsStore } from "./store";

export function useConnectionStats() {
  const peerConnection = useRTCStore(state => state.peerConnection);
  const connected = useRTCStore(state => state.peerConnectionState === "connected");

  useEffect(() => () => useConnectionStatsStore.getState().reset(), []);

  useEffect(() => {
    if (!peerConnection || !connected) return;
    const { start, append } = useConnectionStatsStore.getState();
    start(peerConnection);
    let cancelled = false;

    const poll = async () => {
      if (document.hidden) return;
      const stats = await peerConnection.getStats().catch(() => null);
      if (cancelled || !stats) return;
      append(readSample(stats as unknown as Parameters<typeof readSample>[0], Date.now()));
    };

    void poll();
    const interval = setInterval(poll, POLL_MS);
    return () => {
      cancelled = true;
      clearInterval(interval);
    };
  }, [peerConnection, connected]);
}
