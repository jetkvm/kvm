import { useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";

import { NestedSettingsGroup } from "@components/NestedSettingsGroup";
import { SelectMenuBasic } from "@components/SelectMenuBasic";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import {
  type CertState,
  type TailnetState,
  TailscaleHttpsDialog,
  TailscaleHttpsState,
} from "@components/TailscaleHttps";
import { cx } from "@/cva.config";
import { m } from "@localizations/messages.js";

interface Case {
  id: string;
  name: string;
  mode: string;
  tailnet: TailnetState;
  cert: CertState;
  rateLimited?: boolean;
}

const deviceName = "jetkvm.tail4f2a9c.ts.net";
const retryAfter = new Date(Date.now() + 2 * 24 * 3600 * 1000).toISOString();

const cases: Case[] = [
  {
    id: "ready",
    name: "Ready, not on",
    mode: "self-signed",
    tailnet: "ready",
    cert: "off",
  },
  {
    id: "getting",
    name: "Getting certificate",
    mode: "tailscale",
    tailnet: "ready",
    cert: "getting",
  },
  { id: "on", name: "On", mode: "tailscale", tailnet: "ready", cert: "on" },
  {
    id: "failed-limit",
    name: "Failed: rate limit",
    mode: "tailscale",
    tailnet: "ready",
    cert: "failed",
    rateLimited: true,
  },
  {
    id: "failed",
    name: "Failed: other error",
    mode: "tailscale",
    tailnet: "ready",
    cert: "failed",
  },
  {
    id: "certs-off",
    name: "Tailnet HTTPS off",
    mode: "tailscale",
    tailnet: "certsOff",
    cert: "off",
  },
  {
    id: "headscale",
    name: "Custom control server",
    mode: "tailscale",
    tailnet: "noCerts",
    cert: "off",
  },
  {
    id: "ts-off",
    name: "Tailscale off",
    mode: "tailscale",
    tailnet: "off",
    cert: "off",
  },
  {
    id: "ts-login",
    name: "Tailscale needs login",
    mode: "tailscale",
    tailnet: "needsLogin",
    cert: "off",
  },
  {
    id: "ts-approval",
    name: "Tailscale needs approval",
    mode: "tailscale",
    tailnet: "needsApproval",
    cert: "off",
  },
  {
    id: "ts-connecting",
    name: "Tailscale connecting",
    mode: "tailscale",
    tailnet: "connecting",
    cert: "off",
  },
  {
    id: "on-ts-off",
    name: "On, Tailscale turned off",
    mode: "tailscale",
    tailnet: "off",
    cert: "on",
  },
];

function AccessPage({
  start,
  openedOnName,
  outcome,
}: {
  start: Case;
  openedOnName: boolean;
  outcome: "on" | "failed";
}) {
  const [saved, setSaved] = useState(start.mode);
  const [mode, setMode] = useState(start.mode);
  const [tailnet, setTailnet] = useState(start.tailnet);
  const [cert, setCert] = useState(start.cert);
  const [rateLimited, setRateLimited] = useState(start.rateLimited ?? false);
  const [confirming, setConfirming] = useState(false);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  const getCertificate = () => {
    setSaved("tailscale");
    setCert("getting");
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => {
      setCert(outcome);
      setRateLimited(outcome === "failed");
    }, 2500);
  };

  const changeMode = (value: string) => {
    setMode(value);
    if (value === "tailscale") {
      if (tailnet === "ready") setConfirming(true);
    } else if (value !== "custom") {
      setSaved(value);
      setCert("off");
    }
  };

  return (
    <div className="space-y-4">
      <SettingsPageHeader title={m.access_title()} description={m.access_description()} />
      <SettingsItem
        title={m.access_https_mode_title()}
        badge="Experimental"
        description={m.access_https_description()}
      >
        <SelectMenuBasic
          size="SM"
          value={mode}
          onChange={e => changeMode(e.target.value)}
          options={[
            { value: "disabled", label: m.access_tls_disabled() },
            { value: "self-signed", label: m.access_tls_self_signed() },
            { value: "tailscale", label: m.access_tls_tailscale() },
            { value: "custom", label: m.access_tls_custom() },
          ]}
        />
      </SettingsItem>
      {mode === "tailscale" && (
        <NestedSettingsGroup className="mt-4">
          <TailscaleHttpsState
            facts={{
              tailnet,
              cert: saved === "tailscale" ? cert : "off",
              name: deviceName,
              retryAfter: rateLimited ? retryAfter : undefined,
              openedOnName,
            }}
            actions={{
              onTurnOn: () => setConfirming(true),
              onRetry: getCertificate,
              onTailscaleSettings: () => setTailnet("ready"),
            }}
          />
        </NestedSettingsGroup>
      )}
      <SettingsItem
        title={m.access_authentication_mode_title()}
        description={m.access_auth_mode_password()}
      />
      <TailscaleHttpsDialog
        open={confirming}
        name={deviceName}
        onClose={() => {
          setConfirming(false);
          if (saved !== "tailscale") setMode(saved);
        }}
        onConfirm={() => {
          setConfirming(false);
          getCertificate();
        }}
      />
    </div>
  );
}

function link(params: Record<string, string>) {
  const next = new URLSearchParams(window.location.search);
  for (const [key, value] of Object.entries(params)) next.set(key, value);
  return `?${next}`;
}

export default function PlaygroundHttpsRoute() {
  const [query] = useSearchParams();
  const selected = cases.find(c => c.id === query.get("case"));
  const dark = query.get("theme") !== "light";
  const openedOnName = query.get("via") === "name";
  const outcome = query.get("outcome") === "failed" ? "failed" : "on";

  useEffect(() => {
    document.documentElement.classList.toggle("dark", dark);
  }, [dark]);

  const tab = "block rounded-sm px-2 py-1 hover:bg-blue-50 dark:hover:bg-slate-800";
  const current = "bg-blue-100 font-semibold dark:bg-slate-700";
  const heading =
    "px-2 pt-3 pb-1 text-xs font-semibold tracking-wide text-slate-500 uppercase dark:text-slate-400";

  const shown = selected ? [selected] : cases;
  const reset = `${openedOnName}-${outcome}`;

  return (
    <div className="grid h-screen grid-cols-[260px_1fr] bg-slate-50 text-sm text-black dark:bg-slate-950 dark:text-white">
      <nav className="space-y-0.5 overflow-y-auto border-r border-slate-800/20 p-2 dark:border-slate-300/20">
        <Link to={link({ case: "all" })} className={cx(tab, !selected && current)}>
          All states
        </Link>
        <div className={heading}>State</div>
        {cases.map(c => (
          <Link
            key={c.id}
            to={link({ case: c.id })}
            className={cx(tab, c.id === selected?.id && current)}
          >
            {c.name}
          </Link>
        ))}
        <div className={heading}>Page opened from</div>
        {[
          { id: "lan", name: "LAN address" },
          { id: "name", name: deviceName },
        ].map(o => (
          <Link
            key={o.id}
            to={link({ via: o.id })}
            className={cx(tab, "break-all", (o.id === "name") === openedOnName && current)}
          >
            {o.name}
          </Link>
        ))}
        <div className={heading}>Certificate request</div>
        {(["on", "failed"] as const).map(o => (
          <Link key={o} to={link({ outcome: o })} className={cx(tab, o === outcome && current)}>
            {o === "on" ? "Succeeds" : "Fails"}
          </Link>
        ))}
        <Link to={link({ theme: dark ? "light" : "dark" })} className={cx(tab, "mt-3")}>
          {dark ? "Light theme" : "Dark theme"}
        </Link>
      </nav>

      <main className="overflow-y-auto p-6">
        <div className="flex flex-wrap items-start gap-x-6 gap-y-8">
          {shown.map(c => (
            <section key={`${c.id}-${reset}`} className="w-[560px] shrink-0 space-y-2">
              <h2 className="text-xs font-semibold tracking-wide text-slate-500 uppercase dark:text-slate-400">
                {c.name}
              </h2>
              <div className="rounded-lg border border-slate-800/15 bg-white p-6 dark:border-slate-300/15 dark:bg-slate-900">
                <AccessPage start={c} openedOnName={openedOnName} outcome={outcome} />
              </div>
            </section>
          ))}
        </div>
      </main>
    </div>
  );
}
