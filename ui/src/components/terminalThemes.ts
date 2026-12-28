import type { ITheme } from "@xterm/xterm";

// ANSI colors 0–7 and 8–15 use the same order.
type Colors = [
  black: string,
  red: string,
  green: string,
  yellow: string,
  blue: string,
  magenta: string,
  cyan: string,
  white: string,
];

function palette(
  background: string,
  foreground: string,
  cursor: string,
  selectionBackground: string,
  normal: Colors,
  bright: Colors,
) {
  const [black, red, green, yellow, blue, magenta, cyan, white] = normal;
  const [
    brightBlack,
    brightRed,
    brightGreen,
    brightYellow,
    brightBlue,
    brightMagenta,
    brightCyan,
    brightWhite,
  ] = bright;
  return {
    background,
    foreground,
    cursor,
    cursorAccent: background,
    selectionBackground,
    black,
    red,
    green,
    yellow,
    blue,
    magenta,
    cyan,
    white,
    brightBlack,
    brightRed,
    brightGreen,
    brightYellow,
    brightBlue,
    brightMagenta,
    brightCyan,
    brightWhite,
  } satisfies ITheme;
}

export const terminalThemes = {
  JetKVM: palette(
    "#0d1524",
    "#e2e8f0",
    "#f8fafc",
    "#2563eb66",
    ["#1e293b", "#f87171", "#4ade80", "#facc15", "#60a5fa", "#c084fc", "#22d3ee", "#cbd5e1"],
    ["#64748b", "#fca5a5", "#86efac", "#fde047", "#93c5fd", "#d8b4fe", "#67e8f9", "#f8fafc"],
  ),
  Carbon: palette(
    "#000000",
    "#f5f5f5",
    "#ffffff",
    "#73737388",
    ["#202020", "#ff6060", "#5fe160", "#ffcf40", "#599fff", "#ed78ff", "#24d9ed", "#d4d4d4"],
    ["#909090", "#ff9797", "#97ff86", "#fff780", "#9acaff", "#ffacff", "#84ffff", "#ffffff"],
  ),
  Dusk: palette(
    "#241d34",
    "#ebe1ff",
    "#ffadd6",
    "#9b72dd66",
    ["#382d4d", "#ff849e", "#97dbc1", "#ffca94", "#a9afff", "#e19cff", "#80d9ea", "#d9ccea"],
    ["#9f90b8", "#ffadc2", "#b0f4dc", "#ffe4b9", "#c7caff", "#f0c1ff", "#b3f5ff", "#faf5ff"],
  ),
  Amber: palette(
    "#1e160e",
    "#ffce80",
    "#ffb433",
    "#d5832d66",
    ["#3b2a1c", "#ff8266", "#c2d77a", "#ffbd4f", "#92bad1", "#ee9e94", "#85cabb", "#f4ce98"],
    ["#b28e69", "#ffa28a", "#e5eb91", "#ffdc8a", "#b8d7e9", "#ffbeb3", "#a1edd9", "#fff0ce"],
  ),
  Paper: palette(
    "#fff7e6",
    "#43372a",
    "#a3491d",
    "#de941f55",
    ["#30291f", "#b23128", "#426526", "#915700", "#255d94", "#97406c", "#14696b", "#e4d7bf"],
    ["#806e57", "#c43624", "#517716", "#9e5e00", "#1266bf", "#b02f75", "#007779", "#fffcf5"],
  ),
  Snow: palette(
    "#ffffff",
    "#18243b",
    "#1558cb",
    "#3283ff44",
    ["#111827", "#bd2339", "#09683f", "#875800", "#174ab4", "#8235a9", "#006277", "#dbe3ee"],
    ["#627086", "#d42840", "#04804c", "#a06500", "#135fe1", "#a32eca", "#007b90", "#f5f8fc"],
  ),
};

export type TerminalTheme = keyof typeof terminalThemes;
export const terminalThemeNames = Object.keys(terminalThemes) as TerminalTheme[];

// Older or invalid browser settings can refer to an unavailable palette.
export function selectedTerminalTheme({ terminalTheme }: { terminalTheme: TerminalTheme }) {
  return terminalThemeNames.includes(terminalTheme) ? terminalTheme : "JetKVM";
}
