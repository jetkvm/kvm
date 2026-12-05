import { useEffect } from "react";
import { create } from "zustand";

import { useRTCStore } from "@/hooks/stores";
import type { KeyboardLayout } from "@/keyboardLayouts";
import notifications from "@/notifications";
import { callJsonRpc } from "@/utils/jsonrpc";
import { m } from "@localizations/messages.js";

interface KeyboardLayoutState {
  layout: KeyboardLayout | null;
  channel: RTCDataChannel | null;
}

const useKeyboardLayoutStore = create<KeyboardLayoutState>(() => ({
  layout: null,
  channel: null,
}));

let latestRequest = 0;

export async function loadKeyboardLayout(id?: string) {
  const request = ++latestRequest;
  useKeyboardLayoutStore.setState({ channel: useRTCStore.getState().rpcDataChannel });
  if (!id) {
    const current = await callJsonRpc<string>({ method: "getKeyboardLayout", maxAttempts: 5 });
    if (current.error) throw new Error(current.error.message);
    id = current.result;
  }
  const data = await callJsonRpc<KeyboardLayout>({
    method: "getKeyboardLayoutData",
    params: { id },
    maxAttempts: 5,
  });
  if (data.error) throw new Error(data.error.message);
  if (request === latestRequest) useKeyboardLayoutStore.setState({ layout: data.result });
  return data.result;
}

export default function useKeyboardLayout() {
  const rpcDataChannel = useRTCStore(state => state.rpcDataChannel);
  const { layout, channel } = useKeyboardLayoutStore();

  useEffect(() => {
    if (!rpcDataChannel || rpcDataChannel === useKeyboardLayoutStore.getState().channel) return;
    loadKeyboardLayout().catch(error =>
      notifications.error(m.keyboard_layout_error({ error: String(error) })),
    );
  }, [rpcDataChannel, channel]);

  return layout;
}
