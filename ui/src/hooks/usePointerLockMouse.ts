import { useEffect, useRef } from "react";
import { useParams } from "react-router";

import { useRTCStore } from "@hooks/stores";
import { syncMouseMode } from "@components/UsbDeviceFixes";
import type { UsbDeviceConfig } from "@components/UsbDeviceSetting";
import { callJsonRpc } from "@/utils/jsonrpc";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

class DeviceRefused extends Error {}

async function rpc<T>(method: string, params?: unknown) {
  const response = await callJsonRpc<T>({ method, params, attemptTimeoutMs: 30_000 });
  if (response.error) {
    const { data, message } = response.error;
    throw new DeviceRefused(typeof data === "string" && data ? data : message);
  }
  return response.result;
}

async function followPointerLock(restoreKey: string) {
  const locked = document.pointerLockElement !== null;
  if (!locked && localStorage.getItem(restoreKey) === null) return;

  try {
    const devices = await rpc<UsbDeviceConfig>("getUsbDevices");
    if ((document.pointerLockElement !== null) !== locked) return;
    if (locked ? devices.absolute_mouse : devices.relative_mouse) {
      if (locked) localStorage.setItem(restoreKey, "1");
      const set = { ...devices, absolute_mouse: !locked, relative_mouse: locked };
      await rpc("setUsbDevices", { devices: set });
      syncMouseMode(set);
    }
    if (!locked) localStorage.removeItem(restoreKey);
  } catch (error) {
    if (error instanceof DeviceRefused) {
      notifications.error(m.usb_device_failed_set({ error: error.message }));
    }
    if (locked) document.exitPointerLock();
  }
}

export default function usePointerLockMouse(locked: boolean) {
  const { id = "" } = useParams();
  const rpcDataChannel = useRTCStore(state => state.rpcDataChannel);
  const queue = useRef(Promise.resolve());

  useEffect(() => {
    if (rpcDataChannel?.readyState !== "open") return;
    queue.current = queue.current.then(() =>
      followPointerLock(`absoluteMouseAfterPointerLock:${id}`),
    );
  }, [locked, rpcDataChannel, id]);
}
