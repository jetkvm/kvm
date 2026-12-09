import { lazy, Suspense, useEffect, useMemo, useSyncExternalStore } from "react";

import {
  type OtaState,
  type RpcVideoState,
  type USBStates,
  useDeviceStore,
  useHidStore,
  useRTCStore,
  useUpdateStore,
  useVideoStore,
} from "@hooks/stores";

import { CaseContext } from "./caseContext";
import { caseModules } from "./registry";

const subscribe = (notify: () => void) => {
  window.addEventListener("hashchange", notify);
  window.addEventListener("popstate", notify);
  return () => {
    window.removeEventListener("hashchange", notify);
    window.removeEventListener("popstate", notify);
  };
};

const readHash = () => decodeURIComponent(window.location.hash.slice(1));

const deviceEvents: Record<string, (params: never) => void> = {
  usbState: (state: USBStates) => useHidStore.getState().setUsbState(state),
  otaState: (state: OtaState) => useUpdateStore.getState().setOtaState(state),
  videoInputState: (state: RpcVideoState) => useVideoStore.getState().applyVideoState(state),
  deviceCapabilities: (capabilities: string[]) =>
    useDeviceStore.getState().setCapabilities(capabilities),
  localVersion: (version: { appVersion: string; systemVersion: string }) => {
    useDeviceStore.getState().setAppVersion(version.appVersion);
    useDeviceStore.getState().setSystemVersion(version.systemVersion);
  },
};

function applyDeviceEvent(event: Event) {
  const { method, params } = JSON.parse((event as MessageEvent<string>).data) as {
    method?: string;
    params: never;
  };
  if (method) deviceEvents[method]?.(params);
}

function useLabDeviceRpc() {
  useEffect(() => {
    let mounted = true;
    let close = () => undefined as void;
    void window.labDevice?.then(device => {
      if (!mounted) return;
      const { channel, open } = device.directChannel();
      channel.addEventListener("message", applyDeviceEvent);
      const connect = () => {
        const { rpcDataChannel, peerConnectionState } = useRTCStore.getState();
        if (rpcDataChannel === channel && peerConnectionState === "connected") return;
        useRTCStore.setState({ rpcDataChannel: channel, peerConnectionState: "connected" });
      };
      connect();
      const stop = useRTCStore.subscribe(connect);
      open();
      close = () => {
        stop();
        channel.close();
        useRTCStore.getState().setRpcDataChannel(null);
        useRTCStore.getState().setPeerConnectionState("closed");
      };
    });
    return () => {
      mounted = false;
      close();
    };
  }, []);
}

export default function LabFrame() {
  const hash = useSyncExternalStore(subscribe, readHash);
  const [group, name, only = null] = hash.split("/");
  const entry = `${group}/${name}`;
  const load = caseModules[`./cases/${entry}.lab.tsx`];
  const Cases = useMemo(() => (load ? lazy(load) : null), [load]);
  const context = useMemo(() => ({ entry, only }), [entry, only]);
  useLabDeviceRpc();

  return (
    <div className="min-h-screen space-y-8 bg-white p-6 text-black dark:bg-canvas dark:text-white">
      {Cases ? (
        <CaseContext value={context}>
          <Suspense fallback={null}>
            <Cases />
          </Suspense>
        </CaseContext>
      ) : (
        <p className="text-sm text-slate-500">No case file for “{hash}”.</p>
      )}
    </div>
  );
}
