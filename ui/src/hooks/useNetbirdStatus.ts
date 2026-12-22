import { useCallback, useEffect, useRef, useState } from "react";

import type { NetbirdStatus } from "@hooks/stores";
import { type JsonRpcRequest, useJsonRpc } from "@hooks/useJsonRpc";

export const defaultNetbirdServerURL = "https://api.netbird.io";

export function useNetbirdStatus() {
  const [status, setStatus] = useState<NetbirdStatus | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const revision = useRef(0);

  const onEvent = useCallback((payload: JsonRpcRequest) => {
    if (payload.method !== "netbirdStatus") return;
    revision.current++;
    setUnavailable(false);
    setStatus(payload.params as NetbirdStatus);
  }, []);
  const { send } = useJsonRpc(onEvent);

  const refresh = useCallback(() => {
    const request = ++revision.current;
    void send("getNetbirdStatus", {}, resp => {
      if (revision.current !== request) return;
      setUnavailable("error" in resp);
      if ("error" in resp) return;
      setStatus(resp.result as NetbirdStatus);
    });
  }, [send]);

  useEffect(() => {
    // Safari can suspend the device tab while the user confirms the login.
    const resume = () => {
      if (document.visibilityState === "visible") refresh();
    };
    refresh();
    document.addEventListener("visibilitychange", resume);
    window.addEventListener("focus", resume);
    return () => {
      document.removeEventListener("visibilitychange", resume);
      window.removeEventListener("focus", resume);
    };
  }, [refresh]);

  return { status, unavailable, refresh, send };
}
