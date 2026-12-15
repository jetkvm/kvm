import { useSyncExternalStore } from "react";
import { MoonIcon } from "@solar-icons/react/linear/moon";
import { Sun2Icon } from "@solar-icons/react/linear/sun-2";

import { Button } from "@components/Button";
import { useTheme } from "@hooks/useTheme";
import { m } from "@localizations/messages.js";

const darkScheme = window.matchMedia("(prefers-color-scheme: dark)");

function subscribe(onChange: () => void) {
  darkScheme.addEventListener("change", onChange);
  return () => darkScheme.removeEventListener("change", onChange);
}

export function ThemeSwitch() {
  const [theme, setTheme] = useTheme();
  const systemDark = useSyncExternalStore(subscribe, () => darkScheme.matches);
  const dark = theme === "system" ? systemDark : theme === "dark";

  return (
    <span className="[&_svg]:size-[18px]">
      <Button
        size="XS"
        theme="blank"
        LeadingIcon={dark ? Sun2Icon : MoonIcon}
        aria-label={dark ? m.appearance_theme_light() : m.appearance_theme_dark()}
        onClick={() => setTheme(dark ? "light" : "dark")}
      />
    </span>
  );
}
