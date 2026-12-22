import type { CSSProperties } from "react";

import type { Theme } from "@hooks/useTheme";

const light = {
  "--canvas": "oklch(98.75% 0.002 255)",
  "--column": "#fff",
  "--line": "rgb(2 6 23 / 0.1)",
  "--bar": "#cbd5e1",
} as CSSProperties;

const dark = {
  "--canvas": "oklch(15% 0.03 262)",
  "--column": "oklch(19.5% 0.034 263)",
  "--line": "rgb(255 255 255 / 0.12)",
  "--bar": "#475569",
} as CSSProperties;

const bar = "block h-0.5 rounded-full bg-(--bar)";

function Screen({ style }: { style: CSSProperties }) {
  return (
    <span style={style} className="block size-full overflow-hidden bg-(--canvas)">
      <span className="flex h-2.5 items-center gap-x-1 border-b border-(--line) bg-(--column) px-1.5">
        <span className="size-1 shrink-0 rounded-[1px] bg-blue-600" />
        <span className={`${bar} w-2.5`} />
        <span className={`${bar} w-4`} />
      </span>
      <span className="mt-1.5 ml-1.5 block h-full rounded-tl-[3px] bg-linear-to-br from-indigo-400 via-blue-600 to-slate-900" />
    </span>
  );
}

export function ThemeArt({ theme }: { theme: Theme }) {
  if (theme !== "system") return <Screen style={theme === "dark" ? dark : light} />;

  return (
    <span className="relative block size-full">
      <Screen style={light} />
      <span className="absolute inset-0 [clip-path:polygon(62%_0,100%_0,100%_100%,38%_100%)]">
        <Screen style={dark} />
      </span>
    </span>
  );
}
