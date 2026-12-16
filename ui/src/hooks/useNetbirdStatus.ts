import { useCallback, useEffect, useRef, useState } from "react";

import type { NetbirdStatus } from "@hooks/stores";
import { type JsonRpcRequest, useJsonRpc } from "@hooks/useJsonRpc";

export function useNetbirdStatus() {
  const [status, setStatus] = useState<NetbirdStatus | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const events = useRef(0);

  const onEvent = useCallback((payload: JsonRpcRequest) => {
    if (payload.method !== "netbirdStatus") return;
    events.current++;
    setUnavailable(false);
    setStatus(payload.params as NetbirdStatus);
  }, []);
  const { send } = useJsonRpc(onEvent);

  const refresh = useCallback(() => {
    const before = events.current;
    void send("getNetbirdStatus", {}, resp => {
      if (events.current !== before) return;
      setUnavailable("error" in resp);
      if ("error" in resp) return;
      setStatus(resp.result as NetbirdStatus);
    });
  }, [send]);

  useEffect(refresh, [refresh]);

  return { status, unavailable, refresh, send };
}
