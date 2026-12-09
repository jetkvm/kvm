import { useState } from "react";

import Radio from "@components/Radio";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";

import { Case } from "../../Case";

const modes = [
  { value: "absolute", title: "Absolute", description: "Follows your pointer" },
  { value: "relative", title: "Relative", description: "For games and some BIOS screens" },
];

export default function RadioLab() {
  const [mode, setMode] = useState("absolute");

  return (
    <>
      <Case title="States">
        <Radio aria-label="Selected" name="states" defaultChecked />
        <Radio aria-label="Not selected" name="states" />
        <Radio aria-label="Selected, disabled" name="disabled" defaultChecked disabled />
        <Radio aria-label="Not selected, disabled" name="disabled" disabled />
      </Case>

      <Case title="One choice as settings rows" className="max-w-2xl">
        <SettingsSection title="Mode" footer="A change reconnects the USB devices.">
          {modes.map(option => (
            <SettingsItem key={option.value} title={option.title} description={option.description}>
              <Radio
                name="mode"
                checked={mode === option.value}
                onChange={() => setMode(option.value)}
              />
            </SettingsItem>
          ))}
        </SettingsSection>
      </Case>
    </>
  );
}
