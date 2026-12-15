import { useEffect, useRef, useState } from "react";
import { Link, useLocation, useParams, useSearchParams } from "react-router";

import { cx } from "@/cva.config";

import { entries, groups, type LabEntry, type Theme } from "./registry";

const themeChoices = ["light", "dark", "both"] as const;
const widthChoices = [
  { id: "fit", label: "Fit" },
  { id: "390", label: "390" },
  { id: "768", label: "768" },
  { id: "1280", label: "1280" },
];

function Frame({ entry, theme, visit }: { entry: LabEntry; theme: Theme; visit: number }) {
  const ref = useRef<HTMLIFrameElement>(null);
  const url = entry.url(theme);
  const name = `lab:${theme}:${entry.scenario}`;
  const [initialUrl] = useState(url);
  const [loaded, setLoaded] = useState(false);

  useEffect(() => {
    const frame = ref.current?.contentWindow;
    if (!frame || !loaded) return;
    frame.name = name;
    frame.document.documentElement.classList.toggle("dark", theme === "dark");
    const { pathname, search, hash } = frame.location;
    if (pathname + search + hash === url && !entry.state) return;
    const state = entry.state ? { usr: entry.state, key: "lab", idx: 0 } : null;
    frame.history.replaceState(state, "", url);
    frame.dispatchEvent(new PopStateEvent("popstate", { state }));
  }, [entry, url, name, theme, loaded, visit]);

  return (
    <iframe
      ref={ref}
      name={name}
      src={initialUrl}
      title={`${entry.title}, ${theme}`}
      onLoad={() => setLoaded(true)}
      allow="clipboard-read; clipboard-write; fullscreen; camera; microphone"
      className="h-full w-full border-slate-800/20 bg-white md:rounded-md md:border dark:border-slate-300/20 dark:bg-slate-900"
    />
  );
}

function Choice<T extends string>({
  label,
  choices,
  value,
  onChange,
}: {
  label: string;
  choices: readonly { id: T; label: string }[];
  value: T;
  onChange: (value: T) => void;
}) {
  return (
    <div className="flex items-center gap-x-2">
      <span className="hidden text-xs text-slate-500 md:inline dark:text-slate-400">{label}</span>
      <div className="flex overflow-hidden rounded-sm border border-slate-800/20 dark:border-slate-300/20">
        {choices.map(choice => (
          <button
            key={choice.id}
            onClick={() => onChange(choice.id)}
            className={cx(
              "px-2.5 py-1.5 text-xs capitalize hover:bg-blue-50 md:px-2 md:py-1 dark:hover:bg-slate-800",
              choice.id === value && "bg-blue-100 font-semibold dark:bg-slate-700",
            )}
          >
            {choice.label}
          </button>
        ))}
      </div>
    </div>
  );
}

export default function LabShell() {
  const id = useParams()["*"] ?? "";
  const location = useLocation();
  const [query, setQuery] = useSearchParams();
  const [filter, setFilter] = useState("");
  const [visit, setVisit] = useState(0);
  const [reloads, setReloads] = useState(0);
  const [menuOpen, setMenuOpen] = useState(false);

  const entry = entries.find(candidate => candidate.id === id) ?? entries[0];
  const themeChoice = themeChoices.find(choice => choice === query.get("theme")) ?? "light";
  const width = widthChoices.find(choice => choice.id === query.get("width"))?.id ?? "fit";
  const themes: Theme[] = themeChoice === "both" ? ["light", "dark"] : [themeChoice];

  useEffect(() => {
    document.title = `${entry.title} · JetKVM lab`;
  }, [entry.title]);

  const setParam = (key: string, value: string) => {
    const next = new URLSearchParams(query);
    next.set(key, value);
    setQuery(next, { replace: true });
  };

  const position = entries.indexOf(entry);
  const neighbor = (step: number) => entries[(position + step + entries.length) % entries.length];
  const linkTo = (target: LabEntry) => ({ pathname: `/lab/${target.id}`, search: location.search });
  const stepButton =
    "rounded-sm border border-slate-800/20 px-3 py-1.5 text-xs hover:bg-blue-50 md:hidden dark:border-slate-300/20 dark:hover:bg-slate-800";

  const needle = filter.trim().toLowerCase();
  const visible = entries.filter(
    candidate => !needle || `${candidate.group} ${candidate.title}`.toLowerCase().includes(needle),
  );

  return (
    <div className="flex h-dvh flex-col bg-slate-50 text-sm text-black md:grid md:grid-cols-[240px_1fr] dark:bg-slate-950 dark:text-white">
      <nav
        className={cx(
          "fixed inset-0 z-50 min-h-0 flex-col bg-slate-50 md:static md:flex md:border-r md:border-slate-800/20 dark:bg-slate-950 md:dark:border-slate-300/20",
          menuOpen ? "flex" : "hidden",
        )}
      >
        <div className="space-y-2 p-2">
          <div className="flex items-center justify-between px-2 pt-1 font-semibold">
            JetKVM lab
            <button
              onClick={() => setMenuOpen(false)}
              className="rounded-sm border border-slate-800/20 px-3 py-1.5 text-xs font-normal md:hidden dark:border-slate-300/20"
            >
              Close
            </button>
          </div>
          <input
            type="search"
            value={filter}
            onChange={event => setFilter(event.target.value)}
            placeholder="Filter"
            className="w-full rounded-sm border border-slate-800/20 bg-white px-2 py-2 text-base md:py-1 md:text-sm dark:border-slate-300/20 dark:bg-slate-900"
          />
        </div>
        <div className="min-h-0 flex-1 space-y-0.5 overflow-y-auto p-2 pt-0">
          {groups.map(group => {
            const items = visible.filter(candidate => candidate.group === group);
            if (items.length === 0) return null;
            return (
              <div key={group}>
                <div className="px-2 pt-3 pb-1 text-xs font-semibold tracking-wide text-slate-500 uppercase dark:text-slate-400">
                  {group}
                </div>
                {items.map(item => (
                  <Link
                    key={item.id}
                    to={linkTo(item)}
                    onClick={() => {
                      setVisit(count => count + 1);
                      setMenuOpen(false);
                    }}
                    className={cx(
                      "block rounded-sm px-2 py-2.5 hover:bg-blue-50 md:py-1 dark:hover:bg-slate-800",
                      item.id === entry.id && "bg-blue-100 font-semibold dark:bg-slate-700",
                    )}
                  >
                    {item.title}
                  </Link>
                ))}
              </div>
            );
          })}
        </div>
      </nav>

      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        <header className="flex flex-wrap items-center gap-x-2 gap-y-2 border-b border-slate-800/20 px-2 py-2 md:gap-x-4 md:px-4 dark:border-slate-300/20">
          <button
            onClick={() => setMenuOpen(true)}
            className="mr-auto min-w-0 truncate rounded-sm border border-slate-800/20 px-3 py-1.5 text-left md:hidden dark:border-slate-300/20"
          >
            <span className="text-slate-500 dark:text-slate-400">{entry.group} / </span>
            <span className="font-semibold">{entry.title}</span>
          </button>
          <div className="mr-auto hidden md:block">
            <span className="text-slate-500 dark:text-slate-400">{entry.group} / </span>
            <span className="font-semibold">{entry.title}</span>
          </div>
          <Link
            to={linkTo(neighbor(-1))}
            onClick={() => setVisit(count => count + 1)}
            className={stepButton}
          >
            Previous
          </Link>
          <Link
            to={linkTo(neighbor(1))}
            onClick={() => setVisit(count => count + 1)}
            className={stepButton}
          >
            Next
          </Link>
          <Choice
            label="Theme"
            choices={themeChoices.map(choice => ({ id: choice, label: choice }))}
            value={themeChoice}
            onChange={value => setParam("theme", value)}
          />
          <div className="hidden md:block">
            <Choice
              label="Width"
              choices={widthChoices}
              value={width}
              onChange={value => setParam("width", value)}
            />
          </div>
          <button
            onClick={() => setReloads(count => count + 1)}
            className="rounded-sm border border-slate-800/20 px-2.5 py-1.5 text-xs hover:bg-blue-50 md:px-2 md:py-1 dark:border-slate-300/20 dark:hover:bg-slate-800"
          >
            Reload
          </button>
          <button
            onClick={() =>
              window.open(
                entry.url(themes[0]),
                `lab:${themes[0]}:${entry.scenario}:${Date.now()}:${JSON.stringify(entry.state ?? null)}`,
              )
            }
            className="rounded-sm border border-slate-800/20 px-2.5 py-1.5 text-xs hover:bg-blue-50 md:px-2 md:py-1 dark:border-slate-300/20 dark:hover:bg-slate-800"
          >
            Open in tab
          </button>
        </header>

        <main className="flex min-h-0 flex-1 flex-col gap-2 overflow-x-auto md:flex-row md:gap-4 md:p-4">
          {themes.map(theme => (
            <div
              key={`${theme}:${entry.scenario}:${reloads}`}
              className={cx(
                "min-h-0 flex-1 md:h-full",
                width === "fit" ? "min-w-0" : "md:w-(--lab-width) md:flex-none",
              )}
              style={{ "--lab-width": `${width}px` } as React.CSSProperties}
            >
              <Frame entry={entry} theme={theme} visit={visit} />
            </div>
          ))}
        </main>
      </div>
    </div>
  );
}
