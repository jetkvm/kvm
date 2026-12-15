import { createContext, useContext, useEffect, type ReactNode } from "react";
import { useSearchParams } from "react-router";

import { cx } from "@/cva.config";

export interface SettingsPanelLink {
  id: string;
  label: string;
}

export interface SettingsPanel extends SettingsPanelLink {
  content: ReactNode;
}

export const SettingsPanelsContext = createContext<(panels: SettingsPanelLink[]) => void>(
  () => undefined,
);

export function useSelectSettingsPanel() {
  const [, setSearchParams] = useSearchParams();

  return (id: string | null) =>
    setSearchParams(
      current => {
        const next = new URLSearchParams(current);
        if (id === null) next.delete("panel");
        else next.set("panel", id);
        return next;
      },
      { replace: true },
    );
}

export function SettingsPanels({ panels }: { panels: SettingsPanel[] }) {
  const [searchParams] = useSearchParams();
  const announce = useContext(SettingsPanelsContext);
  const selected = panels.find(panel => panel.id === searchParams.get("panel")) ?? panels[0];
  const links = JSON.stringify(panels.map(({ id, label }) => ({ id, label })));

  useEffect(() => {
    announce(JSON.parse(links) as SettingsPanelLink[]);
    return () => announce([]);
  }, [announce, links]);

  return panels.map(panel => (
    <section
      key={panel.id}
      aria-label={panel.label}
      data-settings-panel
      className={cx("stagger-in space-y-6", panel !== selected && "md:hidden")}
    >
      <h2 className="px-1 text-[17px] leading-6 font-semibold tracking-[-0.01em] text-ink md:hidden">
        {panel.label}
      </h2>
      {panel.content}
    </section>
  ));
}
