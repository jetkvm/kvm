import { ClipboardIcon } from "@phosphor-icons/react/Clipboard";
import { CornersOutIcon } from "@phosphor-icons/react/CornersOut";
import { KeyboardIcon } from "@phosphor-icons/react/Keyboard";

import {
  SplitButtonCaret,
  SplitButtonGroup,
  SplitButtonPrimary,
  type SplitButtonMenuItem,
} from "@components/SplitButton";

import { Case } from "../../Case";

const items: SplitButtonMenuItem[] = [
  { label: "Paste text", icon: ClipboardIcon, onClick: () => undefined, active: true },
  {
    label: "Type text",
    icon: KeyboardIcon,
    description: "Sends key presses",
    onClick: () => undefined,
  },
  { label: "Not available", onClick: () => undefined, disabled: true },
];

export default function SplitButtonLab() {
  return (
    <>
      <Case title="Themes and sizes">
        {(["light", "primary"] as const).map(theme =>
          (["XS", "SM"] as const).map(size => (
            <SplitButtonGroup key={theme + size}>
              <SplitButtonPrimary
                theme={theme}
                size={size}
                label="Paste text"
                icon={ClipboardIcon}
              />
              <SplitButtonCaret theme={theme} size={size} menuItems={items} />
            </SplitButtonGroup>
          )),
        )}
      </Case>

      <Case title="Disabled">
        <SplitButtonGroup>
          <SplitButtonPrimary label="Fullscreen" icon={CornersOutIcon} disabled />
          <SplitButtonCaret menuItems={items} disabled />
        </SplitButtonGroup>
      </Case>
    </>
  );
}
