import { useEffect } from "react";

import { useJsonRpc } from "@hooks/useJsonRpc";
import { useRTCStore } from "@hooks/stores";

interface PauseLeases {
  view: number;
  hiddenTab: number;
  sent: string;
}

const pauseLeases = new WeakMap<RTCDataChannel, PauseLeases>();

/**
 * Pauses the device's video stream while a memory-hungry view is mounted,
 * so the device does not encode video and serve an upload or the media
 * dialog at the same time. Nested views share one lease per RPC channel, so moving from the
 * virtual media popover into the full dialog does not briefly resume video.
 */
export function useVideoStreamPause(enabled = true, kind: "view" | "hiddenTab" = "view"): void {
  const rpcDataChannel = useRTCStore(state => state.rpcDataChannel);
  const { send } = useJsonRpc();

  useEffect(() => {
    if (!enabled || !rpcDataChannel) return;

    const change = (by: number) => {
      const leases = pauseLeases.get(rpcDataChannel) ?? { view: 0, hiddenTab: 0, sent: "" };
      leases[kind] += by;
      const paused = leases.view + leases.hiddenTab > 0;
      const hiddenTab = paused && leases.view === 0;
      const state = `${paused} ${hiddenTab}`;
      if (state !== leases.sent && (paused || leases.sent !== "")) {
        send("setVideoStreamPaused", { paused, hiddenTab });
      }
      leases.sent = state;
      pauseLeases.set(rpcDataChannel, leases);
    };

    let acquired = false;
    const acquire = () => {
      if (acquired || rpcDataChannel.readyState !== "open") return;
      change(1);
      acquired = true;
    };
    if (rpcDataChannel.readyState === "open") {
      acquire();
    } else {
      rpcDataChannel.addEventListener("open", acquire, { once: true });
    }

    return () => {
      rpcDataChannel.removeEventListener("open", acquire);
      if (acquired) change(-1);
    };
  }, [enabled, kind, rpcDataChannel, send]);
}
