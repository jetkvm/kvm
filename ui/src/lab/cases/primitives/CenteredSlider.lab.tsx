import { useState } from "react";

import { CenteredSlider } from "@components/CenteredSlider";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";

import { Case } from "../../Case";

const ranges = [
  { title: "Saturation", min: 0.5, max: 2 },
  { title: "Brightness", min: 0.5, max: 1.5 },
  { title: "Wide below, narrow above", min: 0, max: 1.2 },
];

export default function CenteredSliderLab() {
  const [values, setValues] = useState(ranges.map(() => 1));

  return (
    <Case title="The default sits at the center of every range" className="max-w-2xl">
      <SettingsSection
        title="Color"
        action={{ text: "Reset", onClick: () => setValues(ranges.map(() => 1)) }}
      >
        {ranges.map((range, index) => (
          <SettingsItem
            key={range.title}
            title={range.title}
            description={`${values[index]}x, from ${range.min}x to ${range.max}x`}
          >
            <CenteredSlider
              min={range.min}
              max={range.max}
              value={values[index]}
              valueText={`${values[index]}x`}
              onChange={next =>
                setValues(current => current.map((value, at) => (at === index ? next : value)))
              }
              className="w-40"
            />
          </SettingsItem>
        ))}
      </SettingsSection>
    </Case>
  );
}
