import type { MacroStep } from "@hooks/useKeyboard";
import { keyLabels, type KeyboardLayout, type KeyboardTemplate } from "@/keyboardLayouts";

export interface KeySlot {
  code: string;
  x: number;
  y: number;
  w: number;
  h: number;
  enter?: boolean;
}

export interface Board {
  width: number;
  height: number;
  keys: KeySlot[];
}

type Row = (string | [string, number])[];

const rowY = (row: number) => 1.25 + row;

function row(y: number, keys: Row, x = 0): KeySlot[] {
  return keys.map(entry => {
    const [code, w] = typeof entry === "string" ? [entry, 1] : entry;
    const slot = { code, x, y, w, h: 1 };
    x += w;
    return slot;
  });
}

const digits = [
  "Digit1",
  "Digit2",
  "Digit3",
  "Digit4",
  "Digit5",
  "Digit6",
  "Digit7",
  "Digit8",
  "Digit9",
  "Digit0",
];
const top = ["KeyQ", "KeyW", "KeyE", "KeyR", "KeyT", "KeyY", "KeyU", "KeyI", "KeyO", "KeyP"];
const home = ["KeyA", "KeyS", "KeyD", "KeyF", "KeyG", "KeyH", "KeyJ", "KeyK", "KeyL"];
const bottom = ["KeyZ", "KeyX", "KeyC", "KeyV", "KeyB", "KeyN", "KeyM", "Comma", "Period", "Slash"];

const functionRow: KeySlot[] = [
  ...row(0, ["Escape"]),
  ...row(0, ["F1", "F2", "F3", "F4"], 2),
  ...row(0, ["F5", "F6", "F7", "F8"], 6.5),
  ...row(0, ["F9", "F10", "F11", "F12"], 11),
];

const isoEnter: KeySlot = { code: "Enter", x: 13.5, y: rowY(1), w: 1.5, h: 2, enter: true };

const bottomRow: Row = [
  ["ControlLeft", 1.25],
  ["MetaLeft", 1.25],
  ["AltLeft", 1.25],
  ["Space", 6.25],
  ["AltRight", 1.25],
  ["MetaRight", 1.25],
  ["ContextMenu", 1.25],
  ["ControlRight", 1.25],
];

const mainKeys: Record<KeyboardTemplate, KeySlot[]> = {
  ansi: [
    ...functionRow,
    ...row(rowY(0), ["Backquote", ...digits, "Minus", "Equal", ["Backspace", 2]]),
    ...row(rowY(1), [["Tab", 1.5], ...top, "BracketLeft", "BracketRight", ["Backslash", 1.5]]),
    ...row(rowY(2), [["CapsLock", 1.75], ...home, "Semicolon", "Quote", ["Enter", 2.25]]),
    ...row(rowY(3), [["ShiftLeft", 2.25], ...bottom, ["ShiftRight", 2.75]]),
    ...row(rowY(4), bottomRow),
  ],
  iso: [
    ...functionRow,
    ...row(rowY(0), ["Backquote", ...digits, "Minus", "Equal", ["Backspace", 2]]),
    ...row(rowY(1), [["Tab", 1.5], ...top, "BracketLeft", "BracketRight"]),
    isoEnter,
    ...row(rowY(2), [["CapsLock", 1.75], ...home, "Semicolon", "Quote", "Backslash"]),
    ...row(rowY(3), [["ShiftLeft", 1.25], "IntlBackslash", ...bottom, ["ShiftRight", 2.75]]),
    ...row(rowY(4), bottomRow),
  ],
  jis: [
    ...functionRow,
    ...row(rowY(0), ["Backquote", ...digits, "Minus", "Equal", "Yen", "Backspace"]),
    ...row(rowY(1), [["Tab", 1.5], ...top, "BracketLeft", "BracketRight"]),
    isoEnter,
    ...row(rowY(2), [["CapsLock", 1.75], ...home, "Semicolon", "Quote", "Backslash"]),
    ...row(rowY(3), [["ShiftLeft", 2.25], ...bottom, "KeyRO", ["ShiftRight", 1.75]]),
    ...row(rowY(4), [
      ["ControlLeft", 1.25],
      ["MetaLeft", 1.25],
      ["AltLeft", 1.25],
      ["Muhenkan", 1.25],
      ["Space", 2.5],
      ["Henkan", 1.25],
      ["KatakanaHiragana", 1.25],
      ["AltRight", 1.25],
      ["MetaRight", 1.25],
      ["ContextMenu", 1.25],
      ["ControlRight", 1.25],
    ]),
  ],
};

export function mainBoard(template: KeyboardTemplate): Board {
  return { width: 15, height: rowY(5), keys: mainKeys[template] };
}

export const navigationBoard: Board = {
  width: 3,
  height: rowY(5),
  keys: [
    ...row(0, ["PrintScreen", "ScrollLock", "Pause"]),
    ...row(rowY(0), ["Insert", "Home", "PageUp"]),
    ...row(rowY(1), ["Delete", "End", "PageDown"]),
    ...row(rowY(3), ["ArrowUp"], 1),
    ...row(rowY(4), ["ArrowLeft", "ArrowDown", "ArrowRight"]),
  ],
};

export const combinations: { label: string; steps: MacroStep[] }[] = [
  {
    label: "Ctrl + Alt + Delete",
    steps: [{ keys: ["Delete"], modifiers: ["ControlLeft", "AltLeft"], delay: 100 }],
  },
  {
    label: "Alt + Meta + Escape",
    steps: [{ keys: ["Escape"], modifiers: ["AltLeft", "MetaLeft"], delay: 100 }],
  },
  {
    label: "Ctrl + Alt + Backspace",
    steps: [{ keys: ["Backspace"], modifiers: ["ControlLeft", "AltLeft"], delay: 100 }],
  },
];

export const shortLabels: Record<string, string> = {
  Backspace: "⌫",
  CapsLock: "Caps Lock",
  Delete: "Del",
};

export const enterClip = "polygon(0 0, 100% 0, 100% 100%, 16.667% 100%, 16.667% 50%, 0 50%)";

export interface KeyFace {
  main: string;
  shift?: string;
  altGr?: string;
  dead: boolean;
}

export function hasAltGr(layout: KeyboardLayout) {
  return Object.values(layout.keys).some(legends => !!legends[2] || !!legends[3]);
}

export function keyFace(
  layout: KeyboardLayout | null,
  code: string,
  layer: number,
  capsLock: boolean,
): KeyFace {
  const legends = layout?.keys[code];
  if (!legends || code === "Space") {
    const label = code === "AltRight" && layout && hasAltGr(layout) ? "AltGr" : keyLabels[code];
    return { main: label ?? code, dead: false };
  }
  const isLetter =
    !!legends[0] && legends[0] !== legends[1] && legends[0].toUpperCase() === legends[1];
  const effective = capsLock && isLetter && layer < 2 ? layer ^ 1 : layer;
  const main = legends[effective] ?? "";
  const dead = !!main && !!layout?.dead?.[code]?.includes(main);
  if (layer !== 0) return { main, dead };
  return {
    main,
    shift: !isLetter && legends[1] && legends[1] !== main ? legends[1] : undefined,
    altGr: legends[2] || undefined,
    dead,
  };
}

export function phoneFunctionKeys(template: KeyboardTemplate): string[] {
  return [
    ...["F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12"],
    ...["Insert", "Home", "PageUp", "PrintScreen", "ScrollLock", "Pause"],
    ...["Delete", "End", "PageDown", "CapsLock", "ContextMenu", "MetaRight"],
    ...(template === "jis" ? ["Backquote", "Muhenkan", "Henkan", "KatakanaHiragana"] : []),
  ];
}
