import { MagnifyingGlassIcon } from "@phosphor-icons/react/MagnifyingGlass";

import InputField, { FieldError, InputFieldWithLabel } from "@components/InputField";
import TextArea, { TextAreaWithLabel } from "@components/TextArea";

import { Case } from "../../Case";

const sizes = ["XS", "SM", "MD", "LG"] as const;

export default function InputFieldLab() {
  return (
    <>
      <Case title="Sizes" className="max-w-sm space-y-3">
        {sizes.map(size => (
          <InputField key={size} size={size} placeholder={`Size ${size}`} />
        ))}
      </Case>

      <Case title="With label" className="max-w-sm space-y-4">
        <InputFieldWithLabel label="Hostname" defaultValue="jetkvm" />
        <InputFieldWithLabel
          label="Broadcast address"
          description="Leave empty to use the default address"
          placeholder="255.255.255.255"
        />
        <InputFieldWithLabel label="Password" type="password" defaultValue="secret" />
      </Case>

      <Case title="States" className="max-w-sm space-y-4">
        <InputFieldWithLabel
          label="MAC address"
          defaultValue="02:00:5e:10:20"
          error="Enter a valid MAC address"
        />
        <InputFieldWithLabel label="Device ID" defaultValue="a1b2c3d4e5f60718" disabled />
        <InputFieldWithLabel label="Serial number" defaultValue="JK2-000123" readOnly />
        <FieldError error="An error without a field" />
      </Case>

      <Case title="Leading and trailing elements" className="max-w-sm space-y-3">
        <InputField
          placeholder="Search"
          LeadingElm={<MagnifyingGlassIcon className="h-4 w-4 text-slate-500" />}
        />
        <InputField
          defaultValue="1500"
          TrailingElm={<span className="text-xs text-slate-500">ms</span>}
        />
      </Case>

      <Case title="Text area" className="max-w-sm space-y-4">
        <TextArea placeholder="Paste text here" rows={3} />
        <TextAreaWithLabel
          label="SSH public key"
          description="One key per line"
          rows={3}
          defaultValue="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExampleOnly user@example"
        />
        <TextAreaWithLabel
          label="EDID"
          rows={2}
          defaultValue="00ffff"
          error="The EDID is too short"
        />
      </Case>
    </>
  );
}
