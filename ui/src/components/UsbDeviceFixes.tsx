import { useCallback, useRef, useState } from "react";

import notifications from "@/notifications";
import { Button } from "@components/Button";
import type { UsbDeviceConfig } from "@components/UsbDeviceSetting";
import { type PointerType, useMouseStore } from "@hooks/stores";
import { useHostMediaStore } from "@hooks/useHostMedia";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";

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
  wanted: (keyof UsbDeviceSet)[];
  fixes: UsbDeviceFix[];
}

const deviceNames: Partial<Record<keyof UsbDeviceSet, () => string>> = {
  absolute_mouse: m.usb_device_enable_absolute_mouse_title,
  relative_mouse: m.usb_device_enable_relative_mouse_title,
  keyboard: m.usb_device_enable_keyboard_title,
  mass_storage: m.usb_device_enable_mass_storage_title,
  serial_console: m.usb_device_enable_serial_console_title,
  audio: m.usb_device_enable_audio_title,
  camera: m.usb_device_enable_camera_title,
  microphone: m.usb_device_enable_microphone_title,
  os_services: m.os_services_title,
};

const deviceName = (device: keyof UsbDeviceSet) => deviceNames[device]?.() ?? device;

export function syncUsbDevices(
  devices: Pick<UsbDeviceConfig, "absolute_mouse" | "relative_mouse" | "camera" | "microphone">,
) {
  const media = useHostMediaStore.getState();
  if (!devices.camera) media.stopCamera();
  if (!devices.microphone) media.stopMicrophone();
  useMouseStore
    .getState()
    .setMice({ absolute: devices.absolute_mouse, relative: devices.relative_mouse });
}

export function parsePointerType(value: unknown): PointerType | null {
  return value === "mouse" || value === "pen" || value === "touch" ? value : null;
}

export function usePointerTypeSwitch() {
  const { send } = useJsonRpc();
  const [busy, setBusy] = useState(false);
  const setPointerType = useCallback(
    (type: PointerType, onSet: () => void) => {
      setBusy(true);
      void send("setUsbPointerType", { type }, (resp: JsonRpcResponse) => {
        setBusy(false);
        if ("error" in resp) {
          notifications.error(
            m.usb_device_failed_set({ error: String(resp.error.data || m.unknown_error()) }),
          );
          return;
        }
        useMouseStore.getState().setPointerType(type);
        onSet();
      }).then(sent => {
        if (!sent) setBusy(false);
      });
    },
    [send],
  );
  return { busy, setPointerType };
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
    (set: UsbDeviceSet, keep: (keyof UsbDeviceSet)[], whenFits?: (set: UsbDeviceSet) => void) => {
      const id = ++latestCheck.current;
      void send("checkUsbDevices", { devices: set, keep }, (resp: JsonRpcResponse) => {
        if (id !== latestCheck.current) return;
        if ("error" in resp) return fail(resp);
        setBusy(false);
        const result = resp.result as UsbDeviceCheck;
        if (!result.fits) return setChoice({ set, wanted: keep, fixes: result.fixes });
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
}: {
  usb: Pick<ReturnType<typeof useUsbDeviceSwitch>, "busy" | "choice" | "choose" | "dismiss">;
}) {
  const { choice, busy, choose, dismiss } = usb;
  if (!choice) return null;

  const names = (keys: (keyof UsbDeviceSet)[]) => [...new Set(keys.map(deviceName))].join(", ");
  const enabled = choice.wanted.filter(key => choice.set[key]);
  const title =
    enabled.length > 0
      ? m.usb_fix_title({ device: names(enabled) })
      : m.usb_fix_title_off({ device: names(choice.wanted) });

  return (
    <div className="rounded-lg bg-amber-500/10" data-testid="usb-device-fixes">
      <div className="flex items-start gap-x-3 px-3 py-2.5">
        <div className="min-w-0 flex-1">
          <div className="text-[13px] leading-5 font-medium text-ink">{title}</div>
          <div className="text-xs leading-5 text-ink-muted">
            {choice.fixes.length > 0 ? m.usb_fix_description() : m.usb_fix_none()}
          </div>
        </div>
        <div className="-mr-1 shrink-0">
          <Button
            size="XS"
            theme="blank"
            text={m.cancel()}
            disabled={busy}
            data-testid="usb-device-fixes-cancel"
            onClick={dismiss}
          />
        </div>
      </div>
      {choice.fixes.length > 0 && (
        <ul className="divide-y divide-line border-t border-line">
          {choice.fixes.map(fix => {
            const key = fix.map(c => `${c.device}-${c.enabled ? "on" : "off"}`).join("-");
            return (
              <li key={key} className="flex items-center justify-between gap-x-4 px-3 py-2">
                <div className="text-[13px] leading-5 text-ink">
                  {fix.map(c => (
                    <div key={c.device}>{deviceName(c.device)}</div>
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
    </div>
  );
}
