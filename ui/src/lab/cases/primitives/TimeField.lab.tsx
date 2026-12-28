import { useState } from "react";

import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import { TimeField } from "@components/TimeField";

import { Case } from "../../Case";

const sizes = ["XS", "SM", "MD", "LG"] as const;

export default function TimeFieldLab() {
  const [time, setTime] = useState("20:00");
  const [between, setBetween] = useState("19:15");
  const [start, setStart] = useState("22:00");
  const [end, setEnd] = useState("06:00");
  const [on, setOn] = useState(true);

  return (
    <>
      <Case title="Time field sizes">
        {sizes.map(size => (
          <TimeField
            key={size}
            size={size}
            aria-label={`Time, size ${size}`}
            data-testid={`time-${size}`}
            value={time}
            onChange={setTime}
          />
        ))}
      </Case>

      <Case title="Time field with a 12-hour and a 24-hour clock">
        <TimeField
          locale="en-US"
          aria-label="Time, 12-hour clock"
          data-testid="time-12"
          value={time}
          onChange={setTime}
        />
        <TimeField
          locale="sv-SE"
          aria-label="Time, 24-hour clock"
          data-testid="time-24"
          value={time}
          onChange={setTime}
        />
      </Case>

      <Case title="Time field states">
        <TimeField
          aria-label="A time between two half hours"
          data-testid="time-between"
          value={between}
          onChange={setBetween}
        />
        <TimeField aria-label="Disabled" value="20:00" onChange={() => {}} disabled />
      </Case>

      <Case title="Time fields in a settings row" className="max-w-2xl">
        <SettingsSection>
          <SettingsItem title="Turn off between">
            <div className="flex items-center gap-x-3">
              <div className="flex items-center gap-x-2">
                <TimeField
                  size="SM"
                  aria-label="From"
                  data-testid="time-row-start"
                  value={start}
                  onChange={setStart}
                  disabled={!on}
                />
                <span className="text-sm text-ink-muted">–</span>
                <TimeField
                  size="SM"
                  aria-label="Until"
                  data-testid="time-row-end"
                  value={end}
                  onChange={setEnd}
                  disabled={!on}
                />
              </div>
              <Switch
                aria-label="Turn off between"
                checked={on}
                onChange={e => setOn(e.target.checked)}
              />
            </div>
          </SettingsItem>
        </SettingsSection>
      </Case>
    </>
  );
}
