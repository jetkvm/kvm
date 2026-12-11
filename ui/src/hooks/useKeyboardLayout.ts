import { useEffect } from "react";
import { create } from "zustand";

import { useRTCStore, useVideoStore } from "@/hooks/stores";
import type { KeyboardLayout } from "@/keyboardLayouts";
import notifications from "@/notifications";
import { callJsonRpc } from "@/utils/jsonrpc";
import { m } from "@localizations/messages.js";

const useKeyboardLayoutStore = create<{ layout: KeyboardLayout | null }>(() => ({ layout: null }));

let latestRequest = 0;
let loadedFor: { channel: RTCDataChannel | null; os?: string } | null = null;

export async function loadKeyboardLayout() {
  const request = ++latestRequest;
  const target = {
    channel: useRTCStore.getState().rpcDataChannel,
    os: useVideoStore.getState().osServices.os,
  };
  loadedFor = target;
  const data = await callJsonRpc<KeyboardLayout>({
    method: "getKeyboardLayoutData",
    maxAttempts: 5,
  }).catch((error: unknown) => ({ error: { message: String(error) }, result: null }));
  if (data.error) {
    if (request === latestRequest && loadedFor === target) loadedFor = null;
    throw new Error(data.error.message);
  }
  if (request === latestRequest) useKeyboardLayoutStore.setState({ layout: data.result });
  return data.result;
}

export default function useKeyboardLayout() {
  const rpcDataChannel = useRTCStore(state => state.rpcDataChannel);
  const reportedOs = useVideoStore(state => state.osServices.os);
  const layout = useKeyboardLayoutStore(state => state.layout);

  useEffect(() => {
    if (!rpcDataChannel) return;
    if (loadedFor?.channel === rpcDataChannel && loadedFor.os === reportedOs) return;
    loadKeyboardLayout().catch(error =>
      notifications.error(m.keyboard_layout_error({ error: String(error) })),
    );
  }, [rpcDataChannel, reportedOs]);

  return layout;
}
