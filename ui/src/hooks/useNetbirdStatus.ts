import { useCallback, useEffect, useRef, useState } from "react";

import type { NetbirdStatus } from "@hooks/stores";
import { type JsonRpcRequest, useJsonRpc } from "@hooks/useJsonRpc";

export function useNetbirdStatus() {
  const [status, setStatus] = useState<NetbirdStatus | null>(null);
  const events = useRef(0);

  const onEvent = useCallback((payload: JsonRpcRequest) => {
    if (payload.method !== "netbirdStatus") return;
    events.current++;
    setStatus(payload.params as NetbirdStatus);
  }, []);
  const { send } = useJsonRpc(onEvent);

  const refresh = useCallback(() => {
    const before = events.current;
    void send("getNetbirdStatus", {}, resp => {
      if ("error" in resp || events.current !== before) return;
      setStatus(resp.result as NetbirdStatus);
    });
  }, [send]);

  useEffect(refresh, [refresh]);

  return { status, refresh, send };
}
