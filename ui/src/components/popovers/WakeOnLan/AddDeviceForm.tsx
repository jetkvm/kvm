import { useState, useRef } from "react";
import { ArrowLeftIcon } from "@phosphor-icons/react/ArrowLeft";
import { PlusIcon } from "@phosphor-icons/react/Plus";

import { m } from "@localizations/messages.js";
import { InputFieldWithLabel } from "@components/InputField";
import { Select } from "@components/Select";
import { Button } from "@components/Button";

interface AddDeviceFormProps {
  onAddDevice: (name: string, macAddress: string, broadcastIP?: string) => void;
  setShowAddForm: (show: boolean) => void;
  errorMessage: string | null;
  setErrorMessage: (errorMessage: string | null) => void;
}

export default function AddDeviceForm({
  setShowAddForm,
  onAddDevice,
  errorMessage,
  setErrorMessage,
}: AddDeviceFormProps) {
  const [isDeviceNameValid, setIsDeviceNameValid] = useState<boolean>(false);
  const [isMacAddressValid, setIsMacAddressValid] = useState<boolean>(false);
  const [broadcastMode, setBroadcastMode] = useState<string>("auto");
  const [customBroadcastIP, setCustomBroadcastIP] = useState<string>("");

  const nameInputRef = useRef<HTMLInputElement>(null);
  const macInputRef = useRef<HTMLInputElement>(null);

  return (
    <div className="space-y-4">
      <div className="space-y-3">
        <InputFieldWithLabel
          ref={nameInputRef}
          size="SM"
          placeholder={m.wake_on_lan_add_device_example_device_name()}
          label={m.wake_on_lan_add_device_device_name()}
          required
          onChange={e => {
            setIsDeviceNameValid(e.target.validity.valid);
            setErrorMessage(null);
          }}
          maxLength={30}
        />
        <InputFieldWithLabel
          ref={macInputRef}
          size="SM"
          placeholder="00:b0:d0:63:c2:26"
          label={m.wake_on_lan_add_device_mac_address()}
          onKeyUp={e => e.stopPropagation()}
          required
          pattern="^([0-9a-fA-F][0-9a-fA-F]:){5}([0-9a-fA-F][0-9a-fA-F])$"
          error={errorMessage}
          onChange={e => {
            setIsMacAddressValid(e.target.validity.valid);
            setErrorMessage(null);
          }}
          minLength={17}
          maxLength={17}
          onKeyDown={e => {
            if (isMacAddressValid || isDeviceNameValid) {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                const deviceName = nameInputRef.current?.value || "";
                const macAddress = macInputRef.current?.value || "";
                const broadcastIP = broadcastMode === "custom" ? customBroadcastIP : undefined;
                onAddDevice(deviceName, macAddress, broadcastIP);
              } else if (e.key === "Escape") {
                e.preventDefault();
                setShowAddForm(false);
              }
            }
          }}
        />
        <Select
          size="SM"
          label={m.wake_on_lan_add_device_broadcast_address()}
          fullWidth
          options={[
            { value: "auto", label: m.wake_on_lan_add_device_broadcast_auto() },
            { value: "custom", label: m.wake_on_lan_add_device_broadcast_custom() },
          ]}
          value={broadcastMode}
          onChange={next => setBroadcastMode(next)}
        />
        {broadcastMode === "custom" && (
          <InputFieldWithLabel
            size="SM"
            type="text"
            label={m.wake_on_lan_add_device_broadcast_ip()}
            placeholder="192.168.1.255"
            value={customBroadcastIP}
            onChange={e => setCustomBroadcastIP(e.target.value)}
          />
        )}
      </div>
      <div className="flex items-center justify-end gap-x-2">
        <Button
          size="SM"
          theme="light"
          text={m.back()}
          LeadingIcon={ArrowLeftIcon}
          onClick={() => setShowAddForm(false)}
        />
        <Button
          size="SM"
          theme="primary"
          text={m.wake_on_lan_add_device_save_device()}
          disabled={!isDeviceNameValid || !isMacAddressValid}
          onClick={() => {
            const deviceName = nameInputRef.current?.value || "";
            const macAddress = macInputRef.current?.value || "";
            const broadcastIP = broadcastMode === "custom" ? customBroadcastIP : undefined;
            onAddDevice(deviceName, macAddress, broadcastIP);
          }}
          LeadingIcon={PlusIcon}
        />
      </div>
    </div>
  );
}
