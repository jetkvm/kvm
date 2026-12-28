import { useCallback, useState } from "react";
import { flushSync } from "react-dom";

export type Theme = "system" | "light" | "dark";

export function useTheme() {
  const [theme, setCurrent] = useState<Theme>(() => (localStorage.theme as Theme) || "system");

  const setTheme = useCallback((value: Theme) => {
    if (value === "system") localStorage.removeItem("theme");
    else localStorage.theme = value;

    const shown =
      value === "system"
        ? window.matchMedia("(prefers-color-scheme: dark)").matches
          ? "dark"
          : "light"
        : value;
    const apply = () => {
      const root = document.documentElement;
      root.classList.remove("light", "dark");
      root.classList.add(shown);
      setCurrent(value);
    };

    if (
      !document.startViewTransition ||
      window.matchMedia("(prefers-reduced-motion: reduce)").matches
    ) {
      apply();
      return;
    }
    document.startViewTransition(() => flushSync(apply));
  }, []);

  return [theme, setTheme] as const;
}
