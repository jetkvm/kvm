import { useState } from "react";

import Switch from "@components/Switch";

import { Case } from "../../Case";

export default function SwitchLab() {
  const [checked, setChecked] = useState(true);

  return (
    <>
      <Case title="States">
        <Switch aria-label="On" defaultChecked />
        <Switch aria-label="Off" />
      </Case>

      <Case title="Disabled">
        <Switch aria-label="On, disabled" defaultChecked disabled />
        <Switch aria-label="Off, disabled" disabled />
      </Case>

      <Case title="Controlled, with a label">
        <label className="flex items-center gap-3 text-sm text-ink">
          <Switch checked={checked} onChange={event => setChecked(event.target.checked)} />
          Automatic updates: {checked ? "on" : "off"}
        </label>
      </Case>
    </>
  );
}
