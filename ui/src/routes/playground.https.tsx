import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router";

import { LinkButton } from "@components/Button";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import {
  type CertState,
  type TailnetState,
  TailscaleHttpsDialog,
  TailscaleHttpsState,
} from "@components/TailscaleHttps";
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
    if (value !== "tailscale" && value !== "custom") {
      setSaved(value);
      setCert("off");
    }
  };

  return (
    <>
      <SettingsSection>
        <SettingsItem
          title={m.access_https_mode_title()}
          badge="Experimental"
          description={m.access_https_description()}
        >
          <Select
            size="SM"
            value={mode}
            onChange={next => changeMode(next)}
            options={[
              { value: "disabled", label: m.access_tls_disabled() },
              { value: "self-signed", label: m.access_tls_self_signed() },
              { value: "tailscale", label: m.access_tls_tailscale() },
              { value: "custom", label: m.access_tls_custom() },
            ]}
          />
        </SettingsItem>
        {mode === "tailscale" && (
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
        )}
      </SettingsSection>
      <TailscaleHttpsDialog
        open={confirming}
        name={deviceName}
        onClose={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false);
          getCertificate();
        }}
      />
    </>
  );
}

function link(params: Record<string, string>) {
  const next = new URLSearchParams(window.location.search);
  for (const [key, value] of Object.entries(params)) next.set(key, value);
  return `?${next}`;
}

function Choice({
  label,
  param,
  value,
  options,
}: {
  label: string;
  param: string;
  value: string;
  options: { id: string; name: string }[];
}) {
  return (
    <div className="flex items-center gap-x-1">
      <span className="mr-1 text-xs text-ink-subtle">{label}</span>
      {options.map(option => (
        <LinkButton
          key={option.id}
          size="XS"
          theme={option.id === value ? "light" : "blank"}
          text={option.name}
          to={link({ [param]: option.id })}
        />
      ))}
    </div>
  );
}

export default function PlaygroundHttpsRoute() {
  const [query] = useSearchParams();
  const dark = query.get("theme") === "dark";
  const openedOnName = query.get("via") === "name";
  const outcome = query.get("outcome") === "failed" ? "failed" : "on";

  useEffect(() => {
    document.documentElement.classList.toggle("dark", dark);
  }, [dark]);

  return (
    <div className="min-h-screen bg-column p-6 text-ink">
      <div className="flex flex-wrap gap-x-8 gap-y-2">
        <Choice
          label="Page opened from"
          param="via"
          value={openedOnName ? "name" : "lan"}
          options={[
            { id: "lan", name: "LAN address" },
            { id: "name", name: deviceName },
          ]}
        />
        <Choice
          label="Certificate request"
          param="outcome"
          value={outcome}
          options={[
            { id: "on", name: "Succeeds" },
            { id: "failed", name: "Fails" },
          ]}
        />
      </div>
      <div className="mt-6 grid max-w-[1280px] gap-x-8 gap-y-6 md:grid-cols-2">
        {cases.map(c => (
          <section key={`${c.id}-${openedOnName}-${outcome}`} className="space-y-2">
            <h2 className="px-1 text-xs font-medium text-ink-subtle">{c.name}</h2>
            <AccessPage start={c} openedOnName={openedOnName} outcome={outcome} />
          </section>
        ))}
      </div>
    </div>
  );
}
