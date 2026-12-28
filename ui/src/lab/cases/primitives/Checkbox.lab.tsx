import { useState } from "react";

import { Checkbox, CheckboxWithLabel } from "@components/Checkbox";

import { Case } from "../../Case";

export default function CheckboxLab() {
  const [checked, setChecked] = useState(true);

  return (
    <>
      <Case title="Sizes">
        <Checkbox size="SM" defaultChecked />
        <Checkbox size="MD" defaultChecked />
        <Checkbox size="SM" />
        <Checkbox size="MD" />
      </Case>

      <Case title="Disabled">
        <Checkbox defaultChecked disabled />
        <Checkbox disabled />
      </Case>

      <Case title="With label" className="max-w-md space-y-4">
        <CheckboxWithLabel
          label="Enable the mouse jiggler"
          description="Keeps the target computer awake"
          checked={checked}
          onChange={event => setChecked(event.target.checked)}
        />
        <CheckboxWithLabel label="Label only" />
        <CheckboxWithLabel
          label="Disabled"
          description="The device controls this setting"
          disabled
        />
      </Case>
    </>
  );
}
