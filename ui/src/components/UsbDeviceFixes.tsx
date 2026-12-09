import { useCallback, useRef, useState } from "react";
import { LuTriangleAlert } from "react-icons/lu";

import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { useMouseStore } from "@hooks/stores";
import { useHostMediaStore } from "@hooks/useHostMedia";
import { m } from "@localizations/messages.js";
import Card from "@components/Card";
import { Button } from "@components/Button";
import type { UsbDeviceConfig } from "@components/UsbDeviceSetting";
import notifications from "@/notifications";

export type UsbDeviceSet = UsbDeviceConfig & { os_services?: boolean };

export interface UsbDeviceChange {
  device: keyof UsbDeviceSet;
  enabled: boolean;
}

export type UsbDeviceFix = UsbDeviceChange[];

interface UsbDeviceCheck {
  fits: boolean;
  fixes: UsbDeviceFix[];
}

interface UsbDeviceChoice {
  set: UsbDeviceSet;
  fixes: UsbDeviceFix[];
}

const deviceNames: Partial<Record<keyof UsbDeviceSet, () => string>> = {
  absolute_mouse: m.mouse_title,
  relative_mouse: m.mouse_title,
  mass_storage: m.usb_fix_device_mass_storage,
  serial_console: m.usb_fix_device_serial_console,
  audio: m.usb_fix_device_audio,
  camera: m.usb_fix_device_camera,
  microphone: m.usb_fix_device_microphone,
  os_services: m.os_services_title,
};

const deviceName = (change: UsbDeviceChange) => deviceNames[change.device]?.() ?? change.device;

export function syncUsbDevices(
  devices: Pick<UsbDeviceConfig, "absolute_mouse" | "relative_mouse" | "camera" | "microphone">,
) {
  const media = useHostMediaStore.getState();
  media.setShareDevices(devices.camera || devices.microphone);
  if (!devices.camera) media.stopCamera();
  if (!devices.microphone) media.stopMicrophone();
  if (!devices.absolute_mouse && !devices.relative_mouse) return;
  useMouseStore.getState().setMouseMode(devices.relative_mouse ? "relative" : "absolute");
}

export function useUsbDeviceSwitch(onApplied?: (set: UsbDeviceSet) => void) {
  const { send } = useJsonRpc();
  const [busy, setBusy] = useState(false);
  const [choice, setChoice] = useState<UsbDeviceChoice | null>(null);
  const latestCheck = useRef(0);

  const fail = useCallback((resp: JsonRpcResponse) => {
    setBusy(false);
    if ("error" in resp) {
      notifications.error(
        m.usb_device_failed_set({ error: String(resp.error.data || m.unknown_error()) }),
      );
    }
  }, []);

  const unsent = useCallback((sent: boolean) => {
    if (!sent) setBusy(false);
  }, []);

  const applied = useCallback(
    (set: UsbDeviceSet) => {
      setBusy(false);
      setChoice(null);
      syncUsbDevices(set);
      onApplied?.(set);
    },
    [onApplied],
  );

  const apply = useCallback(
    (set: UsbDeviceSet) => {
      latestCheck.current++;
      setBusy(true);
      void send("setUsbDevices", { devices: set }, (resp: JsonRpcResponse) => {
        if ("error" in resp) return fail(resp);
        applied(set);
      }).then(unsent);
    },
    [send, fail, unsent, applied],
  );

  const check = useCallback(
    (set: UsbDeviceSet, keep: string[], whenFits?: (set: UsbDeviceSet) => void) => {
      const id = ++latestCheck.current;
      void send("checkUsbDevices", { devices: set, keep }, (resp: JsonRpcResponse) => {
        if (id !== latestCheck.current) return;
        if ("error" in resp) return fail(resp);
        setBusy(false);
        const result = resp.result as UsbDeviceCheck;
        if (!result.fits) return setChoice({ set, fixes: result.fixes });
        setChoice(null);
        whenFits?.(set);
      }).then(unsent);
    },
    [send, fail, unsent],
  );

  const request = useCallback(
    (change: Partial<UsbDeviceSet>, whenFits?: (set: UsbDeviceSet) => void) => {
      setBusy(true);
      void send("getUsbDevices", {}, (resp: JsonRpcResponse) => {
        if ("error" in resp) return fail(resp);
        const current: UsbDeviceSet = resp.result as UsbDeviceConfig;
        const keys = Object.keys(change) as (keyof UsbDeviceSet)[];
        if (!whenFits && keys.every(key => current[key] === change[key])) return applied(current);
        check({ ...current, ...change }, keys, whenFits ?? apply);
      }).then(unsent);
    },
    [send, fail, unsent, check, apply, applied],
  );

  const choose = useCallback(
    (fix: UsbDeviceFix) => {
      if (!choice) return;
      apply(fix.reduce((set, c) => ({ ...set, [c.device]: c.enabled }), choice.set));
    },
    [choice, apply],
  );

  const dismiss = useCallback(() => {
    latestCheck.current++;
    setChoice(null);
  }, []);

  return { busy, choice, request, check, apply, choose, dismiss };
}

export function UsbDeviceFixes({
  usb,
  cancel = true,
}: {
  usb: Pick<ReturnType<typeof useUsbDeviceSwitch>, "busy" | "choice" | "choose" | "dismiss">;
  cancel?: boolean;
}) {
  const { choice, busy, choose, dismiss } = usb;
  if (!choice) return null;

  return (
    <Card>
      <div className="space-y-2 p-3" data-testid="usb-device-fixes">
        <div className="flex items-start gap-x-2">
          <LuTriangleAlert className="mt-0.5 h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400" />
          <div className="space-y-0.5">
            <div className="text-sm font-semibold text-black dark:text-white">
              {m.usb_fix_title()}
            </div>
            <div className="text-sm text-slate-700 dark:text-slate-300">
              {choice.fixes.length > 0 ? m.usb_fix_description() : m.usb_fix_none()}
            </div>
          </div>
        </div>
        {choice.fixes.length > 0 && (
          <ul className="divide-y divide-slate-800/10 dark:divide-slate-300/20">
            {choice.fixes.map(fix => {
              const key = fix.map(c => `${c.device}-${c.enabled ? "on" : "off"}`).join("-");
              return (
                <li key={key} className="flex items-center justify-between gap-x-4 py-1.5">
                  <div className="text-sm text-black dark:text-white">
                    {fix.map(c => (
                      <div key={c.device}>{deviceName(c)}</div>
                    ))}
                  </div>
                  <Button
                    size="XS"
                    theme="light"
                    text={
                      fix.every(c => c.enabled) ? m.usb_device_turn_on() : m.usb_device_turn_off()
                    }
                    disabled={busy}
                    data-testid={`usb-device-fix-${key}`}
                    onClick={() => choose(fix)}
                  />
                </li>
              );
            })}
          </ul>
        )}
        {cancel && (
          <div className="flex justify-end">
            <Button
              size="XS"
              theme="blank"
              text={m.cancel()}
              disabled={busy}
              data-testid="usb-device-fixes-cancel"
              onClick={dismiss}
            />
          </div>
        )}
      </div>
    </Card>
  );
}
