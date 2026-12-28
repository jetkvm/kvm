import { useState } from "react";

import { Combobox, type ComboboxOption } from "@components/Combobox";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";

import { Case } from "../../Case";

const sizes = ["XS", "SM", "MD", "LG"] as const;
const rotations = [
  { value: "270", label: "Normal" },
  { value: "90", label: "Inverted" },
];
const qualities = [
  { value: "1", label: "High" },
  { value: "0.5", label: "Medium" },
  { value: "0.1", label: "Low" },
];
const codecs = [
  { value: "auto", label: "Automatic" },
  { value: "h264", label: "H.264" },
  { value: "h265", label: "H.265", disabled: true },
];
const timezones = [
  "UTC",
  "Africa/Cairo",
  "Africa/Johannesburg",
  "America/Anchorage",
  "America/Chicago",
  "America/Denver",
  "America/Los_Angeles",
  "America/New_York",
  "America/Sao_Paulo",
  "Asia/Dubai",
  "Asia/Hong_Kong",
  "Asia/Kolkata",
  "Asia/Seoul",
  "Asia/Singapore",
  "Asia/Tokyo",
  "Australia/Sydney",
  "Europe/Berlin",
  "Europe/London",
  "Europe/Paris",
  "Europe/Stockholm",
  "Pacific/Auckland",
  "Pacific/Honolulu",
].map(zone => ({ value: zone, label: zone }));
const keys: ComboboxOption[] = ["Enter", "Escape", "Tab", "Space", "Backspace", "Delete"].map(
  key => ({ value: key, label: key }),
);

export default function SelectLab() {
  const [rotation, setRotation] = useState("270");
  const [quality, setQuality] = useState("1");
  const [codec, setCodec] = useState("auto");
  const [timezone, setTimezone] = useState("Europe/Stockholm");
  const [key, setKey] = useState<ComboboxOption | null>(keys[0]);
  const [query, setQuery] = useState("");

  return (
    <>
      <Case title="Select sizes">
        {sizes.map(size => (
          <Select
            key={size}
            size={size}
            aria-label={`Display orientation, size ${size}`}
            data-testid={`select-${size}`}
            value={rotation}
            options={rotations}
            onChange={setRotation}
          />
        ))}
      </Case>

      <Case title="Select with label" className="max-w-sm space-y-4">
        <Select
          label="Display orientation"
          description="The orientation of the display on the device"
          value={rotation}
          options={rotations}
          onChange={setRotation}
          fullWidth
        />
        <Select label="Stream quality" value={quality} options={qualities} onChange={setQuality} />
      </Case>

      <Case title="Select states" className="max-w-sm space-y-4">
        <Select label="Disabled" value="270" options={rotations} disabled fullWidth />
        <Select
          label="Error"
          value="270"
          options={rotations}
          error="The device did not accept this value"
          fullWidth
        />
        <Select
          label="Disabled option"
          value={codec}
          options={codecs}
          onChange={setCodec}
          fullWidth
        />
      </Case>

      <Case title="Select with a long list" className="max-w-sm">
        <Select
          label="Time zone"
          data-testid="select-timezone"
          value={timezone}
          options={timezones}
          onChange={setTimezone}
          fullWidth
        />
      </Case>

      <Case title="Select in a settings row" className="max-w-2xl">
        <SettingsSection>
          <SettingsItem title="Stream quality" description="A lower quality uses less data.">
            <Select
              size="SM"
              data-testid="select-row"
              value={quality}
              options={qualities}
              onChange={setQuality}
            />
          </SettingsItem>
          <SettingsItem title="Time zone">
            <Select size="SM" value={timezone} options={timezones} onChange={setTimezone} />
          </SettingsItem>
        </SettingsSection>
      </Case>

      <Case title="Combobox" className="max-w-sm space-y-3">
        {(["XS", "SM", "MD"] as const).map(size => (
          <div key={size} className="relative">
            <Combobox
              size={size}
              value={key}
              onChange={value => setKey(value as ComboboxOption | null)}
              onInputChange={setQuery}
              displayValue={option => option?.label ?? ""}
              options={() =>
                keys.filter(option => option.label.toLowerCase().includes(query.toLowerCase()))
              }
            />
          </div>
        ))}
        <Combobox
          value={key}
          onInputChange={setQuery}
          displayValue={option => option?.label ?? ""}
          options={() => keys}
          disabled
        />
      </Case>
    </>
  );
}
