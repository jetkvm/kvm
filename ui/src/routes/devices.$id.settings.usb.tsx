import { SettingsPageHeader } from "@components/SettingsPageheader";
import { UsbDeviceSetting } from "@components/UsbDeviceSetting";
import { UsbEmulationSetting } from "@components/UsbEmulationSetting";
import { UsbInfoSetting } from "@components/UsbInfoSetting";
import { m } from "@localizations/messages.js";

export default function SettingsUsbRoute() {
  return (
    <>
      <SettingsPageHeader title={m.usb()} description={m.usb_device_description()} />
      <UsbDeviceSetting />
      <UsbInfoSetting />
      <UsbEmulationSetting />
    </>
  );
}
