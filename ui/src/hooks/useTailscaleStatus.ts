import { useCallback, useEffect, useRef, useState } from "react";

import type { TailscaleStatus } from "@hooks/stores";
import { type JsonRpcRequest, useJsonRpc } from "@hooks/useJsonRpc";

export function useTailscaleStatus() {
  const [status, setStatus] = useState<TailscaleStatus | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const revision = useRef(0);

  const onEvent = useCallback((payload: JsonRpcRequest) => {
    if (payload.method !== "tailscaleStatus") return;
    revision.current++;
    setRefreshing(false);
    setUnavailable(false);
    setStatus(payload.params as TailscaleStatus);
  }, []);
  const { send } = useJsonRpc(onEvent);
  const activeSend = useRef<typeof send | null>(null);

  const refresh = useCallback(() => {
    // An action can finish after the page closes or its channel changes.
    const query = activeSend.current;
    if (!query) return;
    const request = ++revision.current;
    const isCurrent = () => revision.current === request && activeSend.current === query;
    setRefreshing(true);
    void query("getTailscaleStatus", {}, resp => {
      // A newer refresh or a pushed status supersedes this request.
      if (!isCurrent()) return;
      setRefreshing(false);
      setUnavailable("error" in resp);
      if ("error" in resp) return;
      setStatus(resp.result as TailscaleStatus);
    }).then(sent => {
      if (!sent && isCurrent()) setRefreshing(false);
    });
  }, []);

  useEffect(() => {
    activeSend.current = send;
    refresh();
    return () => {
      activeSend.current = null;
    };
  }, [send, refresh]);

  // Script installations do not push regular changes. Re-arm the timer
  // after either a reply or an event, only while the page is open.
  useEffect(() => {
    if (refreshing || !status?.installed || status.builtin) return;
    const timer = window.setTimeout(refresh, 10_000);
    return () => window.clearTimeout(timer);
  }, [status, refreshing, refresh]);

  return { status, unavailable, refresh, send };
}
