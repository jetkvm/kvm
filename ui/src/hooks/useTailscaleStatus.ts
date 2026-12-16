import { useCallback, useEffect, useRef, useState } from "react";

import type { TailscaleStatus } from "@hooks/stores";
import { type JsonRpcRequest, useJsonRpc } from "@hooks/useJsonRpc";

export function useTailscaleStatus() {
  const [status, setStatus] = useState<TailscaleStatus | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const events = useRef(0);

  const onEvent = useCallback((payload: JsonRpcRequest) => {
    if (payload.method !== "tailscaleStatus") return;
    events.current++;
    setUnavailable(false);
    setStatus(payload.params as TailscaleStatus);
  }, []);
  const { send } = useJsonRpc(onEvent);

  const refresh = useCallback(() => {
    const before = events.current;
    void send("getTailscaleStatus", {}, resp => {
      if (events.current !== before) return;
      setUnavailable("error" in resp);
      if ("error" in resp) return;
      setStatus(resp.result as TailscaleStatus);
    });
  }, [send]);

  useEffect(refresh, [refresh]);

  // Only the built-in client pushes changes. Schedule the next script query
  // after its previous reply so a slow CLI cannot queue overlapping requests.
  useEffect(() => {
    if (!status?.installed || status.builtin) return;
    const timer = window.setTimeout(refresh, 10_000);
    return () => window.clearTimeout(timer);
  }, [status, refresh]);

  return { status, unavailable, refresh, send };
}
