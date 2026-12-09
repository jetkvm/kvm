import { useEffect } from "react";
import { create } from "zustand";

import { useRTCStore } from "@/hooks/stores";
import type { KeyboardLayout } from "@/keyboardLayouts";
import notifications from "@/notifications";
import { callJsonRpc } from "@/utils/jsonrpc";
import { m } from "@localizations/messages.js";

const useKeyboardLayoutStore = create<{ layout: KeyboardLayout | null }>(() => ({ layout: null }));

let latestRequest = 0;
let loadedChannel: RTCDataChannel | null = null;

export async function loadKeyboardLayout() {
  const request = ++latestRequest;
  const channel = useRTCStore.getState().rpcDataChannel;
  loadedChannel = channel;
  const data = await callJsonRpc<KeyboardLayout>({
    method: "getKeyboardLayoutData",
    maxAttempts: 5,
  }).catch((error: unknown) => ({ error: { message: String(error) }, result: null }));
  if (data.error) {
    if (request === latestRequest && loadedChannel === channel) loadedChannel = null;
    throw new Error(data.error.message);
  }
  if (request === latestRequest) useKeyboardLayoutStore.setState({ layout: data.result });
  return data.result;
}

export default function useKeyboardLayout() {
  const rpcDataChannel = useRTCStore(state => state.rpcDataChannel);
  const layout = useKeyboardLayoutStore(state => state.layout);

  useEffect(() => {
    if (!rpcDataChannel || rpcDataChannel === loadedChannel) return;
    loadKeyboardLayout().catch(error =>
      notifications.error(m.keyboard_layout_error({ error: String(error) })),
    );
  }, [rpcDataChannel]);

  return layout;
}
