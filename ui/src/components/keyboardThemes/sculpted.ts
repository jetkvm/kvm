import { shortLabels } from "@components/virtualKeyboardTemplates";

import type { KeyboardTheme } from ".";

import "./sculpted.css";
import "./rally.css";
import "./phosphor.css";
import "./lagoon.css";

const keycaps = {
  printed: true,
  badge: "JetKVM",
  locks: { num: "Num", caps: "Caps", scroll: "Scroll" },
  labels: {
    AltLeft: "Alt",
    AltRight: "Alt",
    Backspace: "Backspace",
    CapsLock: "Caps",
    ControlLeft: "Ctrl",
    ControlRight: "Ctrl",
    Delete: "Del",
    Insert: "Ins",
    MetaLeft: "Meta",
    MetaRight: "Meta",
    PrintScreen: "Prt\nSc",
    ScrollLock: "Scr\nLk",
    ShiftLeft: "Shift",
    ShiftRight: "Shift",
    Space: "",
    Tab: "Tab",
  },
  narrowLabels: { ...shortLabels, CapsLock: "Caps" },
};

export const rally: KeyboardTheme = {
  ...keycaps,
  name: () => "Rally",
  tone(code, isChar) {
    if (code === "Enter" || code === "Escape" || code.startsWith("Arrow")) return "c";
    return isChar || code === "Space" ? "a" : "b";
  },
};

export const phosphor: KeyboardTheme = {
  ...keycaps,
  name: () => "Phosphor",
  tone(code, isChar) {
    if (code === "Enter" || code === "Escape") return "c";
    return isChar || code === "Space" || code.startsWith("Arrow") ? "a" : "b";
  },
};

export const lagoon: KeyboardTheme = {
  ...keycaps,
  name: () => "Lagoon",
  tone(code, isChar) {
    if (code === "Space" || code === "Enter" || code === "Escape") return "c";
    return isChar ? "a" : "b";
  },
};
