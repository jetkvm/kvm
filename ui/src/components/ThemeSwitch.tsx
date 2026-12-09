import { MoonIcon } from "@solar-icons/react/linear/moon";
import { Sun2Icon } from "@solar-icons/react/linear/sun-2";

import { Button } from "@components/Button";
import { useTheme } from "@hooks/useTheme";
import { m } from "@localizations/messages.js";

export function ThemeSwitch() {
  const [theme, setTheme] = useTheme();
  const dark =
    theme === "system"
      ? window.matchMedia("(prefers-color-scheme: dark)").matches
      : theme === "dark";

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
