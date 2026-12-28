export const DEFAULT_DELAY = 50;
export const MAX_STEPS_PER_MACRO = 10;
export const MAX_TOTAL_MACROS = 25;
export const COPY_SUFFIX = "(copy)";

export const MACRO_PRESETS = [
  { name: "Ctrl+Alt+Del", keys: ["Delete"], modifiers: ["ControlLeft", "AltLeft"] },
  { name: "Alt+Tab", keys: ["Tab"], modifiers: ["AltLeft"] },
  { name: "Alt+F4", keys: ["F4"], modifiers: ["AltLeft"] },
  { name: "Win+L", keys: ["KeyL"], modifiers: ["MetaLeft"] },
  { name: "Ctrl+Alt+Backspace", keys: ["Backspace"], modifiers: ["ControlLeft", "AltLeft"] },
];
