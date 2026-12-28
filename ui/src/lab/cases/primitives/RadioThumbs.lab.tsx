import { useState } from "react";

import { RadioThumb, RadioThumbs } from "@components/RadioThumbs";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import { ThemeArt } from "@components/ThemeArt";
import type { Theme } from "@hooks/useTheme";

import { Case } from "../../Case";

const themes: Theme[] = ["system", "light", "dark"];
const titles: Record<Theme, string> = { system: "System", light: "Light", dark: "Dark" };

export default function RadioThumbsLab() {
  const [theme, setTheme] = useState<Theme>("system");

  const thumbs = (
    <RadioThumbs label="Theme" value={theme} onChange={setTheme}>
      {themes.map(value => (
        <RadioThumb key={value} value={value} title={titles[value]}>
          <ThemeArt theme={value} />
        </RadioThumb>
      ))}
    </RadioThumbs>
  );

  return (
    <>
      <Case title="Alone">{thumbs}</Case>
      <Case title="In a settings row" className="block max-w-[608px]">
        <SettingsSection>
          <SettingsItem title="Theme">{thumbs}</SettingsItem>
        </SettingsSection>
      </Case>
      <Case title="In a settings row, phone width" className="block max-w-[358px]">
        <SettingsSection>
          <SettingsItem title="Theme">{thumbs}</SettingsItem>
        </SettingsSection>
      </Case>
    </>
  );
}
