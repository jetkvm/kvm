import { shortLabels } from "@components/virtualKeyboardTemplates";
import { m } from "@localizations/messages.js";

import "./base.css";
import { breadbin } from "./breadbin";
import { extended } from "./extended";
import { modelM } from "./model-m";
import { lagoon, phosphor, rally } from "./sculpted";
import type { KeySound } from "./sound";
import { spectrum } from "./spectrum";
import { xl } from "./xl";

export type KeyTone = "a" | "b" | "c";

export interface KeyboardTheme {
  name: () => string;
  printed: boolean;
  badge?: string;
  locks?: Record<"num" | "caps" | "scroll", string>;
  labels: Record<string, string>;
  narrowLabels: Record<string, string>;
  sound?: KeySound;
  tone: (code: string, isChar: boolean) => KeyTone;
}

const standard: KeyboardTheme = {
  name: () => m.keyboard_theme_default(),
  printed: false,
  labels: {},
  narrowLabels: shortLabels,
  tone: (code, isChar) => (isChar || code === "Space" ? "a" : "b"),
};

export const keyboardThemes: Record<string, KeyboardTheme> = {
  default: standard,
  "model-m": modelM,
  xl,
  extended,
  spectrum,
  breadbin,
  rally,
  phosphor,
  lagoon,
};

export const keyboardThemeIds = Object.keys(keyboardThemes);

export function keyboardTheme(id: string): KeyboardTheme {
  return keyboardThemes[id] ?? standard;
}
