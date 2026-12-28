import { type ReactNode, useLayoutEffect, useState } from "react";

import { keyboardThemeIds, keyboardThemes } from "@components/keyboardThemes";
import VirtualKeyboard from "@components/VirtualKeyboard";
import PhoneKeyboard from "@components/VirtualKeyboardPhone";
import {
  useHidStore,
  useKeyWearStore,
  useMacrosStore,
  useSettingsStore,
  useUiStore,
  useVideoStore,
} from "@hooks/stores";
import useKeyboardLayout from "@hooks/useKeyboardLayout";

import { Case, Flow, type Play } from "../../Case";
import { click } from "../../play";

const macros = [
  { id: "lock", name: "Lock screen", steps: [], sortOrder: 1 },
  { id: "terminal", name: "Open terminal", steps: [], sortOrder: 2 },
];

const manyMacros = [
  "Ctrl+Alt+Del",
  "Alt+Tab",
  "Alt+F4",
  "Win+L",
  "Lock screen",
  "Open terminal",
  "Task manager",
  "Switch to console 1",
  "Restart the display manager",
].map((name, index) => ({ id: `macro-${index}`, name, steps: [], sortOrder: index + 1 }));

const SHIFT = 0x02;
const KEY_A = 0x04;

const typedText =
  "the quick brown fox jumps over the lazy dog while a sysadmin restarts every server in the rack again and again";
const wornKeys: Record<string, number> = {
  Space: 20000,
  Enter: 9000,
  Backspace: 12000,
  ShiftLeft: 7000,
};
for (const letter of typedText.replaceAll(" ", "")) {
  const code = `Key${letter.toUpperCase()}`;
  wornKeys[code] = (wornKeys[code] ?? 0) + 1400;
}

function Setup({
  open,
  attached = true,
  modifier = 0,
  held = 0,
  capsLock = false,
  theme = "default",
  worn = false,
  targetOff = false,
  macroList = macros,
  children,
}: {
  open: boolean;
  attached?: boolean;
  modifier?: number;
  held?: number;
  capsLock?: boolean;
  theme?: string;
  worn?: boolean;
  targetOff?: boolean;
  macroList?: typeof macros;
  children: ReactNode;
}) {
  const [ready, setReady] = useState(false);
  useLayoutEffect(() => {
    useHidStore.setState(state => ({
      isVirtualKeyboardEnabled: open,
      keysDownState: { modifier, keys: [held, 0, 0, 0, 0, 0] },
      keyboardLedState: { ...state.keyboardLedState, caps_lock: capsLock },
    }));
    useUiStore.setState({ isAttachedVirtualKeyboardVisible: attached });
    useSettingsStore.setState({ keyboardTheme: theme });
    useMacrosStore.setState({ macros: macroList });
    useVideoStore.setState({ hdmiState: targetOff ? "no_signal" : "ready" });
    const presses = useKeyWearStore.getState().presses;
    if (worn) useKeyWearStore.setState({ presses: wornKeys });
    setReady(true);
    return () => {
      if (worn) useKeyWearStore.setState({ presses });
    };
  }, [open, attached, modifier, held, capsLock, theme, worn, targetOff, macroList]);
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
const openMacros: Play = root => click(root, "Macros", key("Macros"));
const noMacros: typeof macros = [];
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
      <Case title="Attached, many macros" {...desktop}>
        <Setup open macroList={manyMacros}>
          <Screen>
            <VirtualKeyboard />
          </Screen>
        </Setup>
      </Case>
      <Case title="Attached, no macros" {...desktop}>
        <Setup open macroList={noMacros}>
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
      {keyboardThemeIds
        .filter(id => id !== "default")
        .flatMap(id => [
          <Case key={id} title={keyboardThemes[id].name()} {...desktop}>
            <Setup open theme={id}>
              <Screen>
                <VirtualKeyboard />
              </Screen>
            </Setup>
          </Case>,
          <Case key={`${id}-held`} title={`${keyboardThemes[id].name()}, keys held`} {...desktop}>
            <Setup open theme={id} modifier={SHIFT} held={KEY_A} capsLock>
              <Screen>
                <VirtualKeyboard />
              </Screen>
            </Setup>
          </Case>,
          <Case
            key={`${id}-german`}
            title={`${keyboardThemes[id].name()}, German`}
            scenario="keyboard-layout-de"
            {...desktop}
          >
            <Setup open theme={id}>
              <Screen>
                <VirtualKeyboard />
              </Screen>
            </Setup>
          </Case>,
          <Case
            key={`${id}-detached`}
            title={`${keyboardThemes[id].name()}, detached`}
            {...desktop}
          >
            <Setup open theme={id} attached={false}>
              <Screen>
                <VirtualKeyboard />
              </Screen>
            </Setup>
          </Case>,
          <Case
            key={`${id}-worn`}
            title={`${keyboardThemes[id].name()}, worn, target off`}
            {...desktop}
          >
            <Setup open theme={id} worn targetOff>
              <Screen>
                <VirtualKeyboard />
              </Screen>
            </Setup>
          </Case>,
        ])}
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
      <Case title="Phone: macros" {...phone} play={openMacros}>
        <Setup open>
          <Screen phone>
            <Phone />
          </Screen>
        </Setup>
      </Case>
      <Case title="Phone: many macros" {...phone} play={openMacros}>
        <Setup open macroList={manyMacros}>
          <Screen phone>
            <Phone />
          </Screen>
        </Setup>
      </Case>
      <Case title="Phone: no macros" {...phone} play={openMacros}>
        <Setup open macroList={noMacros}>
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
