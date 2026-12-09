import { useEffect, useRef, useState } from "react";

import AgentAccessSettings, { AgentAddress, AgentToken } from "@components/AgentAccessSettings";
import AgentOverlay, { AgentPointer } from "@components/AgentOverlay";
import { cx } from "@/cva.config";

const hostWidth = 1920;
const hostHeight = 1080;
const labIdleMs = 5000;
const labConnectMs = 4000;

interface Step {
  ms: number;
  action: (at: { x: number; y: number }) => string;
  move?: { x: number; y: number };
  click?: boolean;
  dragFrom?: { x: number; y: number };
  type?: string;
  enter?: string[];
  reset?: boolean;
}

const px = (at: { x: number; y: number }) =>
  `${Math.round(at.x * hostWidth)}, ${Math.round(at.y * hostHeight)}`;

const script: Step[] = [
  { ms: 1200, action: () => "Took a screenshot", reset: true },
  {
    ms: 900,
    action: at => `Clicked at ${px(at)}`,
    move: { x: 0.3, y: 0.42 },
    click: true,
  },
  {
    ms: 1300,
    action: () => "Typed “systemctl status nginx”",
    type: "systemctl status nginx",
  },
  {
    ms: 1500,
    action: () => "Pressed enter",
    enter: [
      "× nginx.service - A high performance web server",
      "     Active: failed (Result: exit-code) since Thu 14:02:11 CET",
    ],
  },
  { ms: 1400, action: () => "Took a screenshot" },
  {
    ms: 1300,
    action: () => "Typed “sudo systemctl restart nginx”",
    type: "sudo systemctl restart nginx",
  },
  { ms: 1200, action: () => "Pressed enter", enter: [] },
  {
    ms: 1300,
    action: () => "Typed “systemctl is-active nginx”",
    type: "systemctl is-active nginx",
  },
  { ms: 1500, action: () => "Pressed enter", enter: ["active"] },
  {
    ms: 1000,
    action: at => `Clicked at ${px(at)}`,
    move: { x: 0.47, y: 0.935 },
    click: true,
  },
  { ms: 1600, action: () => "Took a screenshot" },
  {
    ms: 1000,
    action: at => `Dragged from ${px(at)}`,
    move: { x: 0.2, y: 0.14 },
    click: true,
  },
  {
    ms: 400,
    action: at => `Dragged to ${px(at)}`,
    move: { x: 0.62, y: 0.3 },
    click: true,
    dragFrom: { x: 0.2, y: 0.14 },
  },
  { ms: 1600, action: () => "Took a screenshot" },
];

const prompt = "adam@server:~$ ";

function FakeDesktop({ lines, typed }: { lines: string[]; typed: string }) {
  return (
    <div className="absolute inset-0 overflow-hidden rounded-md bg-linear-to-br from-slate-700 via-indigo-900 to-slate-900 select-none">
      <div className="flex h-[4%] items-center justify-between bg-black/50 px-3 text-[10px] text-white/80">
        <span>Activities</span>
        <span>Thu 3 Dec 14:03</span>
        <span>⏻</span>
      </div>
      <div className="absolute top-[12%] left-[7%] flex h-[66%] w-[58%] flex-col overflow-hidden rounded-lg bg-[#1e1e2e] shadow-2xl">
        <div className="flex h-7 shrink-0 items-center gap-x-1.5 bg-[#313244] px-3">
          <span className="h-2.5 w-2.5 rounded-full bg-red-400" />
          <span className="h-2.5 w-2.5 rounded-full bg-yellow-400" />
          <span className="h-2.5 w-2.5 rounded-full bg-green-400" />
          <span className="ml-2 text-[10px] text-white/60">adam@server: ~</span>
        </div>
        <div className="grow space-y-0.5 p-3 font-mono text-[11px] leading-snug text-slate-200">
          {lines.map((line, index) => (
            <div key={index} className="whitespace-pre">
              {line}
            </div>
          ))}
          <div className="whitespace-pre">
            {prompt}
            {typed}
            <span className="ml-px inline-block h-3 w-1.5 translate-y-0.5 bg-slate-200" />
          </div>
        </div>
      </div>
      <div className="absolute bottom-[2%] left-1/2 flex -translate-x-1/2 gap-x-2 rounded-xl bg-white/15 p-1.5 backdrop-blur">
        {["bg-sky-400", "bg-orange-400", "bg-emerald-400", "bg-slate-300", "bg-rose-400"].map(c => (
          <span key={c} className={cx("h-7 w-7 rounded-lg", c)} />
        ))}
      </div>
    </div>
  );
}

const sampleTokens: AgentToken[] = [
  {
    id: "1",
    name: "claude-code",
    role: "control",
    client: "claude-code",
    lastUsedAt: new Date(Date.now() - 4 * 60000),
    expiresAt: new Date(Date.now() + 24 * 86400000),
  },
  {
    id: "2",
    name: "ci-rig",
    role: "view",
    client: "api",
    lastUsedAt: new Date(Date.now() - 3 * 86400000),
    expiresAt: null,
  },
  {
    id: "3",
    name: "old-laptop",
    role: "admin",
    client: "codex",
    lastUsedAt: new Date(Date.now() - 9 * 86400000),
    expiresAt: new Date(Date.now() - 3 * 86400000),
  },
];

interface StateTile {
  title: string;
  state: "idle" | "agent" | "person";
  nudge?: boolean;
  kind?: "agent" | "api";
  otherTokens?: number;
  tokenName?: string;
  lastAction?: string;
  pointer?: { x: number; y: number; click?: boolean; dragFrom?: { x: number; y: number } };
}

const stateTiles: StateTile[] = [
  { title: "No agent", state: "idle" },
  {
    title: "Agent has control: move",
    state: "agent",
    lastAction: "Moved to 640, 360",
    pointer: { x: 0.5, y: 0.5 },
  },
  {
    title: "Agent has control: click",
    state: "agent",
    lastAction: "Clicked at 420, 300",
    pointer: { x: 0.33, y: 0.42, click: true },
  },
  {
    title: "Agent has control: drag",
    state: "agent",
    lastAction: "Dragged to 930, 122",
    pointer: { x: 0.73, y: 0.17, click: true, dragFrom: { x: 0.3, y: 0.17 } },
  },
  {
    title: "Agent has control: no pointer (typing)",
    state: "agent",
    lastAction: "Typed 20 character(s) with the en-US layout",
  },
  {
    title: "Agent has control: you clicked or pressed a key",
    state: "agent",
    nudge: true,
    lastAction: "Clicked at 420, 300",
    pointer: { x: 0.33, y: 0.42 },
  },
  {
    title: "You have control (after Take control)",
    state: "person",
    lastAction: "Clicked at 420, 300",
    pointer: { x: 0.33, y: 0.42 },
  },
  {
    title: "API token",
    state: "agent",
    kind: "api",
    tokenName: "backup-script",
    lastAction: "Took a screenshot",
  },
  {
    title: "Two more tokens",
    state: "agent",
    otherTokens: 2,
    lastAction: "Pressed ctrl+c",
    pointer: { x: 0.6, y: 0.6 },
  },
  {
    title: "Long token name and long action",
    state: "agent",
    tokenName: "claude-code-on-the-build-server-in-rack-4",
    lastAction: "Called setOsServicesSettings with video_enabled false and more text",
    pointer: { x: 0.5, y: 0.6 },
  },
  {
    title: "Pointer at the right and bottom edge",
    state: "agent",
    lastAction: "Moved to 1270, 710",
    pointer: { x: 0.99, y: 0.98, click: true },
  },
  {
    title: "Pointer at the top left corner",
    state: "agent",
    lastAction: "Moved to 2, 2",
    pointer: { x: 0.002, y: 0.004, click: true },
  },
];

function StateGrid({ tokenName, columns }: { tokenName: string; columns: number }) {
  const [tick, setTick] = useState(1);
  useEffect(() => {
    const timer = setInterval(() => setTick(value => value + 1), 3000);
    return () => clearInterval(timer);
  }, []);
  return (
    <div
      className="grid gap-5"
      style={{ gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` }}
    >
      {stateTiles.map(tile => (
        <div key={tile.title} className="space-y-1.5">
          <div className="text-xs font-semibold text-slate-700 dark:text-slate-300">
            {tile.title}
          </div>
          <div className="relative aspect-video w-full">
            <FakeDesktop lines={["adam@server:~$ systemctl status nginx"]} typed="" />
            <AgentOverlay
              state={tile.state}
              kind={tile.kind}
              otherTokens={tile.otherTokens}
              tokenName={tile.tokenName ?? tokenName}
              lastAction={tile.lastAction}
              nudge={tile.nudge ? tick : 0}
              pointer={
                tile.pointer && {
                  x: tile.pointer.x,
                  y: tile.pointer.y,
                  clicks: tile.pointer.click ? tick : 0,
                  dragFrom: tile.pointer.dragFrom,
                }
              }
              onTakeControl={() => undefined}
              onResume={() => undefined}
            />
          </div>
        </div>
      ))}
    </div>
  );
}

function newSecret() {
  const bytes = crypto.getRandomValues(new Uint8Array(24));
  return "jk_" + Array.from(bytes, b => b.toString(16).padStart(2, "0")).join("");
}

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <label className="block space-y-1">
      <div className="text-xs font-medium text-slate-600 dark:text-slate-400">{label}</div>
      {children}
    </label>
  );
}

export default function AgentPlaygroundRoute() {
  const [tab, setTab] = useState<"states" | "video" | "settings">("states");
  const [columns, setColumns] = useState(2);

  const [running, setRunning] = useState(false);
  const [active, setActive] = useState(false);
  const [personControl, setPersonControl] = useState(false);
  const [stepIndex, setStepIndex] = useState(0);
  const [pointer, setPointer] = useState<AgentPointer>({
    x: 0.5,
    y: 0.5,
    clicks: 0,
  });
  const [lastAction, setLastAction] = useState("");
  const [lines, setLines] = useState<string[]>([]);
  const [typed, setTyped] = useState("");
  const idleTimer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const [nudge, setNudge] = useState(0);

  const [tokenName, setTokenName] = useState("claude-code");
  const [kind, setKind] = useState<"agent" | "api">("agent");
  const [otherTokens, setOtherTokens] = useState(false);
  const [opened, setOpened] = useState<"mdns" | "ip" | "tailscale" | "cloud">("mdns");
  const [tailscale, setTailscale] = useState(false);
  const [mdns, setMdns] = useState(true);

  const [enabled, setEnabled] = useState(true);
  const [tokens, setTokens] = useState(sampleTokens);
  const [dark, setDark] = useState(() => document.documentElement.classList.contains("dark"));

  useEffect(() => {
    document.documentElement.classList.toggle("dark", dark);
  }, [dark]);

  useEffect(() => {
    if (!running || personControl) return;
    const step = script[stepIndex];
    const timer = setTimeout(() => {
      const at = step.move ?? pointer;
      if (step.reset) {
        setLines([]);
        setTyped("");
      }
      if (step.move || step.click) {
        setPointer(prev => ({
          ...at,
          clicks: prev.clicks + (step.click ? 1 : 0),
          dragFrom: step.dragFrom,
        }));
      }
      if (step.type) setTyped(step.type);
      if (step.enter) {
        setLines(prev => [...prev, prompt + typed, ...(step.enter ?? [])]);
        setTyped("");
      }
      setLastAction(step.action(at));
      setStepIndex((stepIndex + 1) % script.length);
    }, step.ms);
    return () => clearTimeout(timer);
  }, [running, personControl, stepIndex, pointer, typed]);

  const start = () => {
    clearTimeout(idleTimer.current);
    setRunning(true);
    setActive(true);
  };

  const stop = () => {
    setRunning(false);
    clearTimeout(idleTimer.current);
    idleTimer.current = setTimeout(() => {
      setActive(false);
    }, labIdleMs);
  };

  const state = personControl ? "person" : active ? "agent" : "idle";
  const watching = state === "agent";

  const mdnsAddress: AgentAddress = { network: "local", url: "http://jetkvm.local" };
  const ipAddress: AgentAddress = { network: "local", url: "http://192.168.1.64" };
  const tailnetAddress: AgentAddress = {
    network: "tailscale",
    url: "http://jetkvm.tail1a2b3.ts.net",
  };
  const addresses = [
    ...(mdns ? [mdnsAddress] : []),
    ipAddress,
    ...(tailscale ? [tailnetAddress] : []),
  ];
  const defaultAddress =
    opened === "mdns"
      ? mdnsAddress.url
      : opened === "tailscale" || (opened === "cloud" && tailscale)
        ? tailnetAddress.url
        : ipAddress.url;

  return (
    <div className="grid h-full min-h-screen grid-cols-[280px_1fr] bg-slate-50 text-sm text-black dark:bg-slate-900 dark:text-white">
      <nav className="space-y-5 overflow-y-auto border-r border-slate-800/20 p-4 dark:border-slate-300/20">
        <div>
          <div className="text-base font-bold">Agent lab</div>
          <div className="text-xs text-slate-600 dark:text-slate-400">
            Simulated data. No device is connected.
          </div>
        </div>

        <div className="grid grid-cols-2 gap-1 rounded-md bg-slate-200 p-1 dark:bg-slate-800">
          {[false, true].map(value => (
            <button
              key={String(value)}
              onClick={() => setDark(value)}
              className={cx(
                "rounded-sm px-2 py-1 text-xs font-medium",
                dark === value && "bg-white shadow-xs dark:bg-slate-600",
              )}
            >
              {value ? "Dark" : "Light"}
            </button>
          ))}
        </div>

        <div className="grid grid-cols-3 gap-1 rounded-md bg-slate-200 p-1 dark:bg-slate-800">
          {(["states", "video", "settings"] as const).map(value => (
            <button
              key={value}
              onClick={() => setTab(value)}
              className={cx(
                "rounded-sm px-2 py-1 text-xs font-medium capitalize",
                tab === value && "bg-white shadow-xs dark:bg-slate-600",
              )}
            >
              {value}
            </button>
          ))}
        </div>

        {tab === "states" && (
          <div className="space-y-3">
            <div className="text-xs text-slate-600 dark:text-slate-400">
              Each state of the overlay, side by side. A click and a drag play again every 3 s.
            </div>
            <Field label="Token name">
              <input
                value={tokenName}
                onChange={e => setTokenName(e.target.value)}
                className="w-full rounded-sm border border-slate-800/30 bg-white px-2 py-1 text-sm dark:border-slate-300/20 dark:bg-slate-800"
              />
            </Field>
            <Field label="Tiles in a row">
              <select
                value={columns}
                onChange={e => setColumns(Number(e.target.value))}
                className="w-full rounded-sm border border-slate-800/30 bg-white px-2 py-1 text-sm dark:border-slate-300/20 dark:bg-slate-800"
              >
                <option value={1}>1 (full size)</option>
                <option value={2}>2</option>
                <option value={3}>3</option>
              </select>
            </Field>
          </div>
        )}

        {tab === "video" && (
          <>
            <div className="space-y-2">
              <div className="text-xs font-semibold tracking-wide text-slate-500 uppercase">
                Agent run
              </div>
              <button
                onClick={running ? stop : start}
                className={cx(
                  "w-full rounded-sm px-3 py-2 text-sm font-medium text-white",
                  running ? "bg-slate-600 hover:bg-slate-700" : "bg-blue-700 hover:bg-blue-800",
                )}
              >
                {running ? "Stop the agent" : "Start an agent run"}
              </button>
              <div className="text-xs text-slate-600 dark:text-slate-400">
                State: <span className="font-semibold">{state}</span>. After the agent stops, the
                border stays for {labIdleMs / 1000} s here. The device uses 60 s. Your control stays
                until you select Resume.
              </div>
              <div className="text-xs text-slate-600 dark:text-slate-400">
                While the agent has control, your mouse and keys do not go to the computer. A click
                on the screen points you to Take control. After Take control, the agent gets an
                error until you select Resume.
              </div>
              <div className="text-xs text-slate-600 dark:text-slate-400">
                While no agent is active, click the screen to place the agent pointer.
              </div>
            </div>

            <div className="space-y-3">
              <div className="text-xs font-semibold tracking-wide text-slate-500 uppercase">
                Variants
              </div>
              <Field label="Token name">
                <input
                  value={tokenName}
                  onChange={e => setTokenName(e.target.value)}
                  className="w-full rounded-sm border border-slate-800/30 bg-white px-2 py-1 text-sm dark:border-slate-300/20 dark:bg-slate-800"
                />
              </Field>
              <Field label="Token type">
                <select
                  value={kind}
                  onChange={e => setKind(e.target.value as "agent" | "api")}
                  className="w-full rounded-sm border border-slate-800/30 bg-white px-2 py-1 text-sm dark:border-slate-300/20 dark:bg-slate-800"
                >
                  <option value="agent">Agent</option>
                  <option value="api">API</option>
                </select>
              </Field>
              <label className="flex items-center gap-x-2 text-xs">
                <input
                  type="checkbox"
                  checked={otherTokens}
                  onChange={e => setOtherTokens(e.target.checked)}
                />
                Second token active
              </label>
            </div>
          </>
        )}

        {tab === "settings" && (
          <div className="space-y-3">
            <div className="text-xs font-semibold tracking-wide text-slate-500 uppercase">
              Variants
            </div>
            <button
              onClick={() => setTokens([])}
              className="text-xs text-blue-700 underline dark:text-blue-400"
            >
              Remove all tokens
            </button>
            <Field label="You opened the UI through">
              <select
                value={opened}
                onChange={e => {
                  const value = e.target.value as typeof opened;
                  setOpened(value);
                  if (value === "mdns") setMdns(true);
                  if (value === "tailscale") setTailscale(true);
                }}
                className="w-full rounded-sm border border-slate-800/30 bg-white px-2 py-1 text-sm dark:border-slate-300/20 dark:bg-slate-800"
              >
                <option value="mdns">jetkvm.local</option>
                <option value="ip">The local IP address</option>
                <option value="tailscale">The Tailscale address</option>
                <option value="cloud">JetKVM Cloud</option>
              </select>
            </Field>
            <label className="flex items-center gap-x-2 text-xs">
              <input
                type="checkbox"
                checked={tailscale}
                onChange={e => {
                  setTailscale(e.target.checked);
                  if (!e.target.checked && opened === "tailscale") setOpened("ip");
                }}
              />
              Tailscale is on for the JetKVM
            </label>
            <label className="flex items-center gap-x-2 text-xs">
              <input
                type="checkbox"
                checked={mdns}
                onChange={e => {
                  setMdns(e.target.checked);
                  if (!e.target.checked && opened === "mdns") setOpened("ip");
                }}
              />
              mDNS is on for the JetKVM
            </label>
            <div className="text-xs text-slate-600 dark:text-slate-400">
              A new token gets its first call {labConnectMs / 1000} s after you create it.
            </div>
          </div>
        )}
      </nav>

      <main className="overflow-y-auto p-6">
        {tab === "states" && <StateGrid tokenName={tokenName || "agent"} columns={columns} />}

        {tab === "video" && (
          <div
            className={cx(
              "relative aspect-video w-full max-w-5xl",
              watching ? "cursor-default" : "cursor-crosshair",
            )}
            onMouseDown={() => {
              if (state === "agent") setNudge(value => value + 1);
            }}
            onClick={e => {
              if (state === "agent") return;
              const rect = e.currentTarget.getBoundingClientRect();
              setPointer(prev => ({
                x: (e.clientX - rect.left) / rect.width,
                y: (e.clientY - rect.top) / rect.height,
                clicks: prev.clicks + 1,
              }));
            }}
          >
            <FakeDesktop lines={lines} typed={typed} />
            <div onClick={e => e.stopPropagation()} onMouseDown={e => e.stopPropagation()}>
              <AgentOverlay
                state={state}
                kind={kind}
                otherTokens={otherTokens ? 1 : 0}
                tokenName={tokenName || "agent"}
                lastAction={lastAction}
                pointer={pointer}
                nudge={nudge}
                onTakeControl={() => setPersonControl(true)}
                onResume={() => setPersonControl(false)}
              />
            </div>
          </div>
        )}

        {tab === "settings" && (
          <div className="max-w-3xl">
            <AgentAccessSettings
              enabled={enabled}
              tokens={tokens}
              addresses={addresses}
              defaultAddress={defaultAddress}
              throughCloud={opened === "cloud"}
              onEnabledChange={setEnabled}
              onCreate={async (name, role, client, expiresInDays) => {
                const id = newSecret();
                setTokens(prev => [
                  ...prev,
                  {
                    id,
                    name,
                    role,
                    client,
                    lastUsedAt: null,
                    expiresAt:
                      expiresInDays === null
                        ? null
                        : new Date(Date.now() + expiresInDays * 86400000),
                  },
                ]);
                setTimeout(() => {
                  setTokens(prev =>
                    prev.map(token =>
                      token.id === id ? { ...token, lastUsedAt: new Date() } : token,
                    ),
                  );
                }, labConnectMs);
                return { id, secret: newSecret() };
              }}
              onRevoke={id => setTokens(prev => prev.filter(token => token.id !== id))}
            />
          </div>
        )}
      </main>
    </div>
  );
}
