import { useCallback, useEffect, useRef, useState } from "react";

import type { TailscaleStatus } from "@hooks/stores";
import { type JsonRpcRequest, useJsonRpc } from "@hooks/useJsonRpc";

export function useTailscaleStatus() {
  const [status, setStatus] = useState<TailscaleStatus | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const revision = useRef(0);
  const timer = useRef<number | undefined>(undefined);

  const cancelRefresh = useCallback(() => {
    revision.current++;
    window.clearTimeout(timer.current);
  }, []);

  const onEvent = useCallback(
    (payload: JsonRpcRequest) => {
      if (payload.method !== "tailscaleStatus") return;
      cancelRefresh();
      setUnavailable(false);
      setStatus(payload.params as TailscaleStatus);
    },
    [cancelRefresh],
  );
  const { send } = useJsonRpc(onEvent);

  const refresh = useCallback(
    function refresh() {
      cancelRefresh();
      const request = revision.current;
      void send("getTailscaleStatus", {}, resp => {
        // A newer refresh or a pushed status supersedes this request.
        if (revision.current !== request) return;
        setUnavailable("error" in resp);
        if ("error" in resp) return;
        const next = resp.result as TailscaleStatus;
        setStatus(next);
        // Only the built-in client pushes changes. Wait for the previous CLI
        // query to finish before scheduling another one.
        if (next.installed && !next.builtin) timer.current = window.setTimeout(refresh, 10_000);
      });
    },
    [send, cancelRefresh],
  );

  useEffect(() => {
    refresh();
    return cancelRefresh;
  }, [refresh, cancelRefresh]);

  return { status, unavailable, refresh, send };
}
