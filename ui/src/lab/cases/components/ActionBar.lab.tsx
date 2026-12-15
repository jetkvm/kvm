import { useEffect, useState } from "react";

import Actionbar from "@components/ActionBar";
import { Button } from "@components/Button";
import { NavbarBrand, NavbarUser } from "@components/Header";
import { useSettingsStore, useVideoStore } from "@hooks/stores";

import { Case } from "../../Case";

type Load = "basic" | "everything";

const loads: { id: Load; label: string }[] = [
  { id: "basic", label: "Basic" },
  { id: "everything", label: "Everything" },
];
type Account = "none" | "password" | "cloud";

const accounts: { id: Account; label: string }[] = [
  { id: "none", label: "No password" },
  { id: "password", label: "Password" },
  { id: "cloud", label: "Cloud" },
];
const presets = [390, 768, 1024, 1280];
const MIN = 320;
const MAX = 1600;
const noFullscreen = () => Promise.resolve();

export default function ActionBarLab() {
  const [width, setWidth] = useState<number | null>(null);
  const [load, setLoad] = useState<Load>("everything");
  const [account, setAccount] = useState<Account>("cloud");

  useEffect(() => {
    const everything = load === "everything";
    useSettingsStore.setState({ developerMode: everything });
    useVideoStore.setState({ guestTerminal: everything });
  }, [load]);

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
          <span className="text-xs font-medium text-ink-subtle">Actions</span>
          {loads.map(({ id, label }) => (
            <Button
              key={id}
              size="XS"
              theme="blank"
              text={label}
              aria-pressed={load === id}
              onClick={() => setLoad(id)}
            />
          ))}
        </div>
        <div className="flex items-center gap-x-2">
          <span className="text-xs font-medium text-ink-subtle">Account</span>
          {accounts.map(({ id, label }) => (
            <Button
              key={id}
              size="XS"
              theme="blank"
              text={label}
              aria-pressed={account === id}
              onClick={() => setAccount(id)}
            />
          ))}
        </div>
      </div>

      <Case title="Action bar" className="block">
        <div
          style={{ width: width ?? "100%", maxWidth: "100%" }}
          className="overflow-hidden rounded-xl bg-column ring-1 ring-line"
        >
          <Actionbar
            requestFullscreen={noFullscreen}
            lead={<NavbarBrand />}
            trail={
              <NavbarUser
                isLoggedIn={account !== "none"}
                userEmail={account === "cloud" ? "user@example.com" : undefined}
                links={account === "cloud" ? [{ title: "Cloud devices", to: "#" }] : []}
              />
            }
          />
          <div className="h-48 bg-linear-to-br from-slate-700 to-slate-900" />
        </div>
      </Case>
    </>
  );
}
