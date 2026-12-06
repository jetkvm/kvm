export type KeyboardTemplate = "ansi" | "iso" | "jis";

export interface KeyStroke {
  key: string;
  modifiers?: string[];
}

export interface KeyboardLayoutInfo {
  id: string;
  name: string;
}

export interface KeyboardLayout extends KeyboardLayoutInfo {
  template: KeyboardTemplate;
  keys: Record<string, string[]>;
  dead?: Record<string, string[]>;
  chars: Record<string, KeyStroke[]>;
}

export const modifierLabels: Record<string, string> = {
  ControlLeft: "Left Ctrl",
  ControlRight: "Right Ctrl",
  ShiftLeft: "Left Shift",
  ShiftRight: "Right Shift",
  AltLeft: "Left Alt",
  AltRight: "Right Alt",
  MetaLeft: "Left Meta",
  MetaRight: "Right Meta",
  AltGr: "AltGr",
};

export const keyLabels: Record<string, string> = {
  AltLeft: "Alt ⌥",
  AltRight: "⌥ Alt",
  ArrowDown: "↓",
  ArrowLeft: "←",
  ArrowRight: "→",
  ArrowUp: "↑",
  Backquote: "半/全",
  CapsLock: "Caps Lock ⇪",
  ControlLeft: "Ctrl ⌃",
  ControlRight: "⌃ Ctrl",
  Delete: "Delete ⌦",
  Escape: "Esc",
  ContextMenu: "Menu",
  MetaLeft: "Meta ⌘",
  MetaRight: "⌘ Meta",
  PageDown: "PgDn",
  PageUp: "PgUp",
  ShiftLeft: "Shift ⇧",
  ShiftRight: "⇧ Shift",
  Tab: "Tab ⇥",
  Numpad0: "Num 0",
  Numpad1: "Num 1",
  Numpad2: "Num 2",
  Numpad3: "Num 3",
  Numpad4: "Num 4",
  Numpad5: "Num 5",
  Numpad6: "Num 6",
  Numpad7: "Num 7",
  Numpad8: "Num 8",
  Numpad9: "Num 9",
  NumpadAdd: "Num +",
  NumpadSubtract: "Num -",
  NumpadMultiply: "Num *",
  NumpadDivide: "Num /",
  NumpadDecimal: "Num .",
  NumpadEqual: "Num =",
  NumpadEnter: "Num Enter",
  NumpadInsert: "Ins",
  NumpadDelete: "Del",
  NumLock: "Num Lock",
  PrintScreen: "Prt Sc",
  ScrollLock: "Scr Lk",
  SystemRequest: "Sys Rq",
  Henkan: "変換",
  Muhenkan: "無変換",
  KatakanaHiragana: "ひらがな",
};

export function keyLabel(layout: KeyboardLayout | null, key: string): string {
  const legend = layout?.keys[key]?.[0];
  if (legend && legend.trim()) return legend;
  return keyLabels[key] ?? key;
}

export function missingChars(layout: KeyboardLayout, text: string) {
  const normalized = text.replace(/\r\n?/g, "\n").normalize("NFC");
  return [...new Set(Array.from(normalized).filter(char => !layout.chars[char]))];
}
