import type { KeyboardTheme } from ".";

import "./model-m.css";
import clicks from "./model-m.wav";

const lightFunctionKeys = new Set(["F1", "F2", "F3", "F4", "F9", "F10", "F11", "F12"]);

export const modelM: KeyboardTheme = {
  name: () => "Model M",
  printed: true,
  badge: "JetKVM",
  locks: { num: "Num\nLock", caps: "Caps\nLock", scroll: "Scroll\nLock" },
  labels: {
    AltGr: "Alt Gr",
    AltLeft: "Alt",
    AltRight: "Alt",
    Backspace: "← Backspace",
    CapsLock: "Caps Lock",
    ContextMenu: "Menu",
    ControlLeft: "Ctrl",
    ControlRight: "Ctrl",
    Delete: "Delete",
    Enter: "↵ Enter",
    MetaLeft: "Meta",
    MetaRight: "Meta",
    PageDown: "Page\nDown",
    PageUp: "Page\nUp",
    Pause: "Pause",
    PrintScreen: "Print\nScreen",
    ScrollLock: "Scroll\nLock",
    ShiftLeft: "⇧ Shift",
    ShiftRight: "⇧ Shift",
    Space: "",
    Tab: "Tab ↹",
  },
  narrowLabels: { Backspace: "←" },
  sound: {
    url: clicks,
    volume: 0.7,
    down: [
      [0, 0.103],
      [0.107, 0.103],
      [0.214, 0.073],
      [0.291, 0.103],
      [0.398, 0.083],
    ],
    up: [
      [0.485, 0.103],
      [0.592, 0.103],
      [0.699, 0.103],
      [0.806, 0.103],
      [0.913, 0.103],
    ],
  },
  tone: (code, isChar) => (isChar || code === "Space" || lightFunctionKeys.has(code) ? "a" : "b"),
};
