import { type ReactNode, useLayoutEffect, useState } from "react";

import VirtualKeyboard from "@components/VirtualKeyboard";
import PhoneKeyboard from "@components/VirtualKeyboardPhone";
import { useHidStore, useMacrosStore, useUiStore } from "@hooks/stores";
import useKeyboardLayout from "@hooks/useKeyboardLayout";

import { Case, Flow, type Play } from "../../Case";
import { click } from "../../play";

const macros = [
  { id: "lock", name: "Lock screen", steps: [], sortOrder: 1 },
  { id: "terminal", name: "Open terminal", steps: [], sortOrder: 2 },
];

const SHIFT = 0x02;

function Setup({
  open,
  attached = true,
  modifier = 0,
  children,
}: {
  open: boolean;
  attached?: boolean;
  modifier?: number;
  children: ReactNode;
}) {
  const [ready, setReady] = useState(false);
  useLayoutEffect(() => {
    useHidStore.setState({
      isVirtualKeyboardEnabled: open,
      keysDownState: { modifier, keys: [0, 0, 0, 0, 0, 0] },
    });
    useUiStore.setState({ isAttachedVirtualKeyboardVisible: attached });
    useMacrosStore.setState({ macros });
    setReady(true);
  }, [open, attached, modifier]);
  return ready ? children : null;
}

function Screen({ children, phone }: { children: ReactNode; phone?: boolean }) {
  return (
    <div
      className={
        phone
          ? "flex h-[420px] w-full flex-col overflow-hidden rounded-xl bg-canvas ring-1 ring-line"
          : "flex h-[560px] w-full [transform:translateZ(0)] flex-col overflow-hidden rounded-xl bg-canvas ring-1 ring-line"
      }
    >
      <div className="flex min-h-0 flex-1 items-center justify-center text-[13px] text-ink-subtle">
        Video
      </div>
      {children}
    </div>
  );
}

const noop = () => Promise.resolve();
const ran = () => Promise.resolve(true);

function Phone() {
  const layout = useKeyboardLayout();
  return (
    <PhoneKeyboard
      layout={layout}
      downKeys={new Set()}
      handleKeyPress={noop}
      executeMacro={ran}
      typeText={noop}
    />
  );
}

const key = (code: string) => `[data-code="${code}"]`;
const openFunctions: Play = root => click(root, "Fn", key("Fn"));
const holdModifiers: Play = async root => {
  await click(root, "Ctrl", key("ControlLeft"));
  await click(root, "Shift", key("ShiftLeft"));
  await click(root, "Shift", key("ShiftLeft"));
};

const desktop = { className: "", width: 1000 };
const phone = { className: "", width: 390 };

export default function VirtualKeyboardLab() {
  return (
    <Flow>
      <Case title="Attached" {...desktop}>
        <Setup open>
          <Screen>
            <VirtualKeyboard />
          </Screen>
        </Setup>
      </Case>
      <Case title="Attached, Shift held" {...desktop}>
        <Setup open modifier={SHIFT}>
          <Screen>
            <VirtualKeyboard />
          </Screen>
        </Setup>
      </Case>
      <Case title="Detached" {...desktop}>
        <Setup open attached={false}>
          <Screen>
            <VirtualKeyboard />
          </Screen>
        </Setup>
      </Case>
      <Case title="Phone: closed" {...phone}>
        <Setup open={false}>
          <Screen phone>
            <Phone />
          </Screen>
        </Setup>
      </Case>
      <Case title="Phone: key bar" {...phone}>
        <Setup open>
          <Screen phone>
            <Phone />
          </Screen>
        </Setup>
      </Case>
      <Case title="Phone: modifiers held" {...phone} play={holdModifiers}>
        <Setup open>
          <Screen phone>
            <Phone />
          </Screen>
        </Setup>
      </Case>
      <Case title="Phone: function keys" {...phone} play={openFunctions}>
        <Setup open>
          <Screen phone>
            <Phone />
          </Screen>
        </Setup>
      </Case>
    </Flow>
  );
}
