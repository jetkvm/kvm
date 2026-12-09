import { PaperPlaneRightIcon } from "@phosphor-icons/react/PaperPlaneRight";
import { PlusIcon } from "@phosphor-icons/react/Plus";
import { TrashIcon } from "@phosphor-icons/react/Trash";
import { useState } from "react";

import { m } from "@localizations/messages.js";
import { Button } from "@components/Button";
import { FieldError } from "@components/InputField";

export interface StoredDevice {
  name: string;
  macAddress: string;
  broadcastIP?: string;
}

interface DeviceListProps {
  storedDevices: StoredDevice[];
  errorMessage: string | null;
  onSendMagicPacket: (macAddress: string, broadcastIP?: string) => void;
  onDeleteDevice: (index: number) => void;
  onClose: () => void;
  setShowAddForm: (show: boolean) => void;
}

export default function DeviceList({
  storedDevices,
  errorMessage,
  onSendMagicPacket,
  onDeleteDevice,
  onClose,
  setShowAddForm,
}: DeviceListProps) {
  const [deleteIndex, setDeleteIndex] = useState<number | null>(null);

  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <div className="divide-y divide-line rounded-xl bg-surface">
          {storedDevices.map((device, index) => (
            <div key={index} className="group flex items-center justify-between gap-x-3 px-4 py-3">
              <div className="min-w-0 space-y-0.5">
                <p className="truncate text-[13px] leading-5 font-medium text-ink">
                  {device?.name}
                </p>
                <p className="text-[12.5px] leading-[18px] text-ink-muted tabular-nums">
                  {device.macAddress?.toLowerCase()}
                </p>
              </div>

              {deleteIndex === index ? (
                <div className="flex shrink-0 items-center gap-x-1.5">
                  <Button
                    size="XS"
                    theme="blank"
                    text={m.cancel()}
                    onClick={() => setDeleteIndex(null)}
                  />
                  <Button
                    size="XS"
                    theme="danger"
                    text={m.delete()}
                    onClick={() => {
                      onDeleteDevice(index);
                      setDeleteIndex(null);
                    }}
                  />
                </div>
              ) : (
                <div className="flex shrink-0 items-center gap-x-1.5">
                  <div className="opacity-0 transition-opacity duration-150 group-hover:opacity-100 focus-within:opacity-100 pointer-coarse:opacity-100">
                    <Button
                      size="XS"
                      theme="blank"
                      LeadingIcon={TrashIcon}
                      onClick={() => setDeleteIndex(index)}
                      aria-label={m.wake_on_lan_device_list_delete_device()}
                    />
                  </div>
                  <Button
                    size="XS"
                    theme="light"
                    text={m.wake_on_lan_device_list_wake()}
                    LeadingIcon={PaperPlaneRightIcon}
                    onClick={() => onSendMagicPacket(device.macAddress, device.broadcastIP)}
                  />
                </div>
              )}
            </div>
          ))}
        </div>
        {errorMessage && <FieldError error={errorMessage} />}
      </div>
      <div className="flex items-center justify-end gap-x-2">
        <Button size="SM" theme="light" text={m.close()} onClick={onClose} />
        <Button
          size="SM"
          theme="primary"
          text={m.wake_on_lan_device_list_add_new_device()}
          onClick={() => setShowAddForm(true)}
          LeadingIcon={PlusIcon}
        />
      </div>
    </div>
  );
}
