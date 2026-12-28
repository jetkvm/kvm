import { useLayoutEffect, useState } from "react";

import Actionbar from "@components/ActionBar";
import { Button } from "@components/Button";
import { NavbarBrand } from "@components/Header";
import MacroBar, { MacroStrip } from "@components/MacroBar";
import { useHidStore, useMacrosStore } from "@hooks/stores";

import { Case } from "../../Case";

const names = [
  "Lock screen",
  "Open terminal",
  "Ctrl+Alt+Del",
  "Alt+Tab",
  "Alt+F4",
  "Win+L",
  "Task manager",
  "Switch to console 1",
  "Restart the display manager",
  "Ctrl+Alt+Backspace",
  "Show desktop",
  "Screenshot",
];
const all = names.map((name, index) => ({
  id: `macro-${index}`,
  name,
  steps: [],
  sortOrder: index + 1,
}));

const counts = [0, 1, 2, 5, 12];
const presets = [640, 768, 1024, 1280];
const MIN = 640;
const MAX = 1600;
const noFullscreen = () => Promise.resolve();
const ran = () => Promise.resolve(true);

export default function MacroBarLab() {
  const [width, setWidth] = useState<number | null>(null);
  const [count, setCount] = useState(2);
  const [ready, setReady] = useState(false);
  const keyboardOpen = useHidStore(state => state.isVirtualKeyboardEnabled);

  useLayoutEffect(() => {
    useMacrosStore.setState({ macros: all.slice(0, count), initialized: true });
    setReady(true);
  }, [count]);

  return (
    <>
      <div className="sticky top-0 z-30 -mx-6 -mt-6 flex flex-wrap items-center gap-x-8 gap-y-2 border-b border-line bg-column/90 px-6 py-3 backdrop-blur">
        <div className="flex items-center gap-x-2">
          <span className="text-xs font-medium text-ink-subtle">Width</span>
          <input
            type="range"
            aria-label="Width"
            min={MIN}
            max={MAX}
            step={10}
            value={width ?? MAX}
            onChange={event => setWidth(Number(event.target.value))}
            className="w-56 accent-accent"
          />
          <span className="w-10 text-xs text-ink tabular-nums">{width ?? "Fit"}</span>
          {presets.map(preset => (
            <Button
              key={preset}
              size="XS"
              theme="blank"
              text={String(preset)}
              aria-pressed={width === preset}
              onClick={() => setWidth(preset)}
            />
          ))}
          <Button
            size="XS"
            theme="blank"
            text="Fit"
            aria-pressed={width === null}
            onClick={() => setWidth(null)}
          />
        </div>
        <div className="flex items-center gap-x-2">
          <span className="text-xs font-medium text-ink-subtle">Macros</span>
          {counts.map(value => (
            <Button
              key={value}
              size="XS"
              theme="blank"
              text={String(value)}
              aria-pressed={count === value}
              onClick={() => setCount(value)}
            />
          ))}
        </div>
        <div className="flex items-center gap-x-2">
          <span className="text-xs font-medium text-ink-subtle">Virtual keyboard</span>
          {[false, true].map(open => (
            <Button
              key={String(open)}
              size="XS"
              theme="blank"
              text={open ? "Open" : "Closed"}
              aria-pressed={keyboardOpen === open}
              onClick={() => useHidStore.setState({ isVirtualKeyboardEnabled: open })}
            />
          ))}
        </div>
      </div>

      {ready && (
        <>
          <Case title="Under the action bar" className="block">
            <div
              style={{ width: width ?? "100%", maxWidth: "100%", height: 320 }}
              className="grid grid-rows-(--grid-layout) overflow-hidden rounded-xl bg-column ring-1 ring-line"
            >
              <div className="flex min-h-[39.5px] min-w-0 flex-col">
                <div className="flex flex-col">
                  <Actionbar requestFullscreen={noFullscreen} lead={<NavbarBrand />} />
                  <MacroBar />
                </div>
              </div>
              <div className="row-start-2 h-full overflow-hidden bg-linear-to-br from-slate-700 to-slate-900" />
            </div>
          </Case>

          <Case title="Alone" className="block">
            <div
              style={{ width: width ?? "100%", maxWidth: "100%" }}
              className="overflow-hidden rounded-xl bg-column ring-1 ring-line"
            >
              <MacroBar />
              <div className="h-24 bg-linear-to-br from-slate-700 to-slate-900" />
            </div>
          </Case>

          <Case title="In the keyboard header" className="block">
            <div
              style={{ width: width ?? "100%", maxWidth: "100%" }}
              className="flex h-11 items-center rounded-xl bg-column px-3 ring-1 ring-line"
            >
              <div className="flex min-w-0 flex-1">
                <MacroStrip executeMacro={ran} />
              </div>
            </div>
          </Case>
        </>
      )}
    </>
  );
}
