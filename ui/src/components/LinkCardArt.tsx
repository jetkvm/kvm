import { ArrowElbowDownLeftIcon } from "@phosphor-icons/react/ArrowElbowDownLeft";
import { ArrowLineDownIcon } from "@phosphor-icons/react/ArrowLineDown";
import { DiscIcon } from "@phosphor-icons/react/Disc";
import { FileArchiveIcon } from "@phosphor-icons/react/FileArchive";
import { FileTextIcon } from "@phosphor-icons/react/FileText";
import { FolderSimpleIcon } from "@phosphor-icons/react/FolderSimple";
import { GlobeIcon } from "@phosphor-icons/react/Globe";
import { LaptopIcon } from "@phosphor-icons/react/Laptop";
import { MonitorIcon } from "@phosphor-icons/react/Monitor";
import { TimerIcon } from "@phosphor-icons/react/Timer";

import { isMac } from "@/utils";
import { JetKVMMarkIcon, NetbirdIcon, TailscaleIcon } from "@components/Icons";

const bar = "block h-1.5 rounded-full";

const panel =
  "block h-[104px] rounded-tl-xl bg-control p-1.5 text-[11.5px] leading-5 shadow-panel ring-1 ring-line dark:bg-surface-strong";
const row = "flex h-7 items-center gap-x-2 px-2";
const picked = `${row} rounded-md bg-accent/10 text-accent-ink dark:bg-accent/25`;

const glyph = "size-3.5 shrink-0";

function TerminalArt({
  lines,
  prompt,
  sign,
}: {
  lines: [string, string?][];
  prompt: string;
  sign: string;
}) {
  return (
    <span className="block h-[104px] rounded-tl-xl bg-[#0d1524] px-3.5 pt-3 font-mono text-[11px] leading-[19px] ring-1 shadow-panel ring-white/10">
      {lines.map(([command, output]) => (
        <span key={command} className="block whitespace-nowrap text-slate-200">
          <span className="text-slate-500">$ </span>
          {command}
          {output && <span className="block text-slate-400">{output}</span>}
        </span>
      ))}
      <span className="block whitespace-nowrap">
        <span className="text-green-400">{prompt}</span>
        <span className="text-slate-400">:~{sign} </span>
        <span className="inline-block h-[13px] w-[7px] translate-y-0.5 bg-slate-300" />
      </span>
    </span>
  );
}

export function SshArt() {
  return <TerminalArt lines={[["ssh root@jetkvm"]]} prompt="root@jetkvm" sign="#" />;
}

export function ShellArt() {
  return <TerminalArt lines={[["hostname", "build-server"]]} prompt="user@build-server" sign="$" />;
}

export function VersionArt({ current }: { current: string | null }) {
  return (
    <span className={panel}>
      <span className={`${row} text-ink-muted`}>
        {current ? (
          <span className="font-mono tabular-nums">{current}</span>
        ) : (
          <span className={`${bar} w-10 bg-line-strong`} />
        )}
        <span className="size-1 rounded-full bg-ink-faint" />
        <span className={`${bar} w-12 bg-line-strong`} />
      </span>
      <span className={`${picked} justify-between`}>
        <span className="font-mono font-medium tabular-nums">0.4.9</span>
        <ArrowLineDownIcon weight="bold" className="mr-7 size-3.5" />
      </span>
      <span className={row}>
        <span className={`${bar} w-9 bg-line-strong`} />
        <span className={`${bar} w-14 bg-line`} />
      </span>
    </span>
  );
}

export function CloudArt() {
  return (
    <span className={panel}>
      <span className={`${row} text-ink-muted`}>
        <GlobeIcon className={glyph} />
        <span className="font-mono whitespace-nowrap">app.jetkvm.com</span>
      </span>
      <span className={picked}>
        <JetKVMMarkIcon className={glyph} />
        <span className="font-medium whitespace-nowrap">JetKVM</span>
        <span className="flex items-center gap-x-1 whitespace-nowrap text-accent-ink/60">
          <span className="size-1.5 rounded-full bg-green-500" />
          Online
        </span>
      </span>
      <span className={`${row} text-ink-faint`}>
        <JetKVMMarkIcon className={glyph} />
        <span className={`${bar} w-14 bg-line-strong`} />
      </span>
    </span>
  );
}

export function TailnetArt() {
  return (
    <span className={panel}>
      <span className={`${row} text-ink-muted`}>
        <TailscaleIcon className={glyph} />
        <span className={`${bar} w-16 bg-line-strong`} />
      </span>
      <span className={`${picked} font-mono`}>
        <JetKVMMarkIcon className={glyph} />
        <span className="font-medium whitespace-nowrap">jetkvm</span>
        <span className="whitespace-nowrap text-accent-ink/60">100.64.0.7</span>
      </span>
      <span className={`${row} font-mono text-ink-muted`}>
        <LaptopIcon className={glyph} />
        <span className="whitespace-nowrap">laptop</span>
        <span className={`${bar} w-12 bg-line-strong`} />
      </span>
    </span>
  );
}

export function NetbirdArt() {
  return (
    <span className={panel}>
      <span className={`${row} text-ink-muted`}>
        <NetbirdIcon className={glyph} />
        <span className={`${bar} w-16 bg-line-strong`} />
      </span>
      <span className={`${picked} font-mono`}>
        <JetKVMMarkIcon className={glyph} />
        <span className="font-medium whitespace-nowrap">jetkvm</span>
        <span className="whitespace-nowrap text-accent-ink/60">100.92.0.7</span>
      </span>
      <span className={`${row} font-mono text-ink-muted`}>
        <LaptopIcon className={glyph} />
        <span className="whitespace-nowrap">laptop</span>
        <span className={`${bar} w-12 bg-line-strong`} />
      </span>
    </span>
  );
}

export function WireguardArt() {
  return (
    <span className={panel}>
      <span className={`${picked} font-mono`}>
        <FileTextIcon weight="fill" className={glyph} />
        <span className="font-medium whitespace-nowrap">jetkvm.conf</span>
      </span>
      <span className={`${row} font-mono text-ink-muted`}>
        <GlobeIcon className={glyph} />
        <span className="whitespace-nowrap">vpn.example.com</span>
      </span>
      <span className={`${row} font-mono text-ink-muted`}>
        <JetKVMMarkIcon className={glyph} />
        <span className="whitespace-nowrap">10.8.0.5</span>
        <span className={`${bar} w-10 bg-line-strong`} />
      </span>
    </span>
  );
}

export function InstallerArt() {
  return (
    <span className={panel}>
      <span className={picked}>
        <DiscIcon weight="fill" className={glyph} />
        <span className="font-mono font-medium whitespace-nowrap">jetkvm-os-services.iso</span>
      </span>
      <span className={row}>
        <span className="size-3.5 shrink-0 rounded-sm bg-line-strong" />
        <span className={`${bar} w-20 bg-line-strong`} />
      </span>
      <span className={row}>
        <span className="size-3.5 shrink-0 rounded-sm bg-line-strong" />
        <span className={`${bar} w-14 bg-line-strong`} />
      </span>
    </span>
  );
}

export const keycap =
  "inline-flex h-[18px] items-center rounded-[5px] bg-control px-1.5 font-mono text-[10.5px] leading-none font-medium whitespace-nowrap shadow-[0_1px_0_rgb(15_23_42/0.14)] ring-1 ring-accent-ink/25 dark:bg-surface";

export function MacroArt() {
  return (
    <span className={panel}>
      <span className={`${picked} gap-x-1!`}>
        <span className={keycap}>Ctrl</span>
        <span className="text-accent-ink/50">+</span>
        <span className={keycap}>Alt</span>
        <span className="text-accent-ink/50">+</span>
        <span className={keycap}>Del</span>
      </span>
      <span className={`${row} text-ink-muted`}>
        <TimerIcon className={glyph} />
        <span className="font-mono whitespace-nowrap">200 ms</span>
      </span>
      <span className={`${row} text-ink-faint`}>
        <ArrowElbowDownLeftIcon className={glyph} />
        <span className={`${bar} w-12 bg-line-strong`} />
      </span>
    </span>
  );
}

export function VideoArt() {
  return (
    <span className={panel}>
      <span className={`${row} text-ink-muted`}>
        <MonitorIcon className={glyph} />
        <span className="font-mono whitespace-nowrap tabular-nums">1920 × 1080</span>
        <span className="whitespace-nowrap text-ink-faint">HDMI</span>
      </span>
      <span className={picked}>
        <MonitorIcon weight="fill" className={glyph} />
        <span className="font-mono font-medium whitespace-nowrap tabular-nums">3840 × 2160</span>
        <span className="whitespace-nowrap text-accent-ink/60">60 fps</span>
      </span>
      <span className={row}>
        <span className="size-3.5 shrink-0 rounded-sm bg-line-strong" />
        <span className={`${bar} w-16 bg-line-strong`} />
      </span>
    </span>
  );
}

function Chord({ letter }: { letter: string }) {
  const keys = isMac() ? ["⌘", "⇧", letter] : ["Ctrl", "Shift", letter];
  return (
    <span className="flex items-center gap-x-1">
      {keys.map(key => (
        <span key={key} className={keycap}>
          {key}
        </span>
      ))}
    </span>
  );
}

export function ClipboardArt() {
  return (
    <span className={panel}>
      <span className={`${row} justify-between text-ink-muted`}>
        <Chord letter="C" />
        <span className="mr-7 whitespace-nowrap">Copy</span>
      </span>
      <span className={`${picked} justify-between`}>
        <Chord letter="V" />
        <span className="mr-7 font-medium whitespace-nowrap">Paste</span>
      </span>
      <span className={row}>
        <span className={`${bar} w-20 bg-line-strong`} />
      </span>
    </span>
  );
}

export function FileArt() {
  return (
    <span className={panel}>
      <span className={`${row} text-ink-muted`}>
        <FolderSimpleIcon className={glyph} />
        <span className="whitespace-nowrap">Downloads</span>
      </span>
      <span className={picked}>
        <FileArchiveIcon weight="fill" className={glyph} />
        <span className="font-mono font-medium whitespace-nowrap">backup.tar.gz</span>
        <span className="relative h-1.5 w-12 shrink-0 overflow-hidden rounded-full bg-accent/20">
          <span className="absolute inset-y-0 left-0 w-2/3 rounded-full bg-accent" />
        </span>
      </span>
      <span className={row}>
        <span className="size-3.5 shrink-0 rounded-sm bg-line-strong" />
        <span className={`${bar} w-14 bg-line-strong`} />
      </span>
    </span>
  );
}
