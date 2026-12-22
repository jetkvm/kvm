import { useCallback, useEffect, useRef, useState } from "react";

import { useRTCStore, type VncState } from "@hooks/stores";
import { type JsonRpcRequest, useJsonRpc } from "@hooks/useJsonRpc";

export function useVncState() {
  const channel = useRTCStore(store => store.rpcDataChannel);
  const [state, setState] = useState<VncState | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const revision = useRef(0);

  const onEvent = useCallback((payload: JsonRpcRequest) => {
    if (payload.method !== "vncState") return;
    revision.current++;
    setUnavailable(false);
    setState(payload.params as VncState);
  }, []);
  const { send } = useJsonRpc(onEvent);

  const refresh = useCallback(() => {
    const request = ++revision.current;
    void send("getVNCState", {}, resp => {
      if (revision.current !== request) return;
      if ("error" in resp) {
        if (resp.error.code === -32601) {
          setUnavailable(true);
          setState(null);
        }
        return;
      }
      setUnavailable(false);
      setState(resp.result as VncState);
    });
  }, [send]);

  const apply = useCallback((next: VncState) => {
    revision.current++;
    setState(next);
  }, []);

  useEffect(() => {
    // Settings stays mounted across disconnects. Wait for a snapshot from this channel.
    setState(null);
    setUnavailable(false);
  }, [channel]);

  useEffect(refresh, [refresh]);

  useEffect(() => {
    if (!channel || state || unavailable) return;
    // Retry a missed initial read once, then only when the user returns to the tab.
    const retry = window.setTimeout(refresh, 3000);
    window.addEventListener("focus", refresh);
    return () => {
      window.clearTimeout(retry);
      window.removeEventListener("focus", refresh);
    };
  }, [channel, state, unavailable, refresh]);

  return { state, unavailable, refresh, apply, send };
}
