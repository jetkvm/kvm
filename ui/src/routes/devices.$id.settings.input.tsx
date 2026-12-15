import { KeyboardSettings } from "@components/KeyboardSettings";
import { MouseSettings } from "@components/MouseSettings";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { m } from "@localizations/messages.js";

export default function SettingsInputRoute() {
  return (
    <>
      <SettingsPageHeader
        title={m.settings_keyboard_and_mouse()}
        description={m.keyboard_and_mouse_description()}
      />
      <KeyboardSettings />
      <MouseSettings />
    </>
  );
}
