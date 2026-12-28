import { CaretDownIcon } from "@phosphor-icons/react/CaretDown";
import { CaretUpIcon } from "@phosphor-icons/react/CaretUp";
import { XIcon } from "@phosphor-icons/react/X";
import { SettingsIcon } from "@solar-icons/react/linear/settings";
import { FitAddon } from "@xterm/addon-fit";
import { useEffect, useState } from "react";
import { useXTerm } from "react-xtermjs";

import { Button } from "@components/Button";
import Modal from "@components/Modal";
import { selectedTerminalTheme, terminalThemes } from "@components/terminalThemes";
import { useSettingsStore } from "@hooks/stores";
import { m } from "@localizations/messages.js";
import SettingsAppearanceRoute from "@routes/devices.$id.settings.appearance";

import { Case } from "../../Case";

const terminalOptions = {
  fontFamily: "'Source Code Pro Variable', Menlo, Monaco, 'Courier New', monospace",
  fontSize: 13,
  cursorStyle: "block",
  cursorBlink: true,
  convertEol: true,
  disableStdin: true,
  theme: terminalThemes.JetKVM,
} as const;

const ansi = (code: number, text: string) => `\x1b[${code}m${text}\x1b[0m`;
const prompt = `${ansi(32, "root@jetkvm")}:${ansi(94, "~")}# `;
const swatches = (start: number) =>
  Array.from({ length: 8 }, (_, i) => ansi(start + i, "  ")).join(" ");

const sample = [
  prompt + "ip -br addr",
  `lo      ${ansi(90, "UNKNOWN")}   127.0.0.1/8`,
  `eth0    ${ansi(32, "UP")}        ${ansi(36, "192.168.1.42/24")}`,
  `usb0    ${ansi(31, "DOWN")}`,
  "",
  prompt + "ls -F /",
  ["bin/", "dev/", "etc/", "home/", "lib/", "mnt/"].map(dir => ansi(94, dir)).join("  "),
  `${ansi(96, "linuxrc@")}  ${ansi(94, "root/")}  ${ansi(94, "tmp/")}  ${ansi(94, "usr/")}  ${ansi(94, "var/")}`,
  "",
  prompt + "logread | tail -4",
  `12:04:01 ${ansi(35, "kernel")}   ${ansi(33, "USB disconnected")}`,
  `12:04:02 ${ansi(35, "kernel")}   ${ansi(91, "Device offline")}`,
  `12:04:05 ${ansi(36, "jetkvm")}   USB connected`,
  `12:04:06 ${ansi(36, "jetkvm")}   ${ansi(92, "Video ready")}`,
  "",
  prompt + "./colors.sh",
  `Normal  ${swatches(40)}`,
  `Bright  ${swatches(100)}`,
  "",
  prompt,
].join("\n");

function Preview() {
  const { ref, instance } = useXTerm({ options: terminalOptions });
  const theme = terminalThemes[useSettingsStore(selectedTerminalTheme)];

  useEffect(() => {
    const element = ref.current;
    if (!instance || !element) return;
    const fit = new FitAddon();
    instance.loadAddon(fit);
    fit.fit();
    instance.write(sample);
    const observer = new ResizeObserver(() => fit.fit());
    observer.observe(element);
    return () => observer.disconnect();
  }, [instance, ref]);

  useEffect(() => {
    if (instance) instance.options.theme = theme;
  }, [instance, theme]);

  return (
    <div className="h-[460px] overflow-hidden px-4 py-3" style={{ background: theme.background }}>
      <div ref={ref} className="size-full" />
    </div>
  );
}

export default function TerminalThemesLab() {
  const [open, setOpen] = useState(true);
  const [settingsOpen, setSettingsOpen] = useState(false);

  return (
    <Case
      title="Terminal toolbar"
      className="max-w-4xl overflow-hidden rounded-xl ring-1 ring-line"
    >
      <div className="flex h-10 items-center gap-x-1 border-b border-line bg-column pr-1.5 pl-4">
        <h2 className="mr-auto truncate font-display text-[13px] leading-5 font-medium text-ink">
          {m.kvm_terminal()}
        </h2>
        <Button
          size="XS"
          theme="blank"
          text={m.action_bar_settings()}
          LeadingIcon={SettingsIcon}
          aria-haspopup="dialog"
          onClick={() => setSettingsOpen(true)}
        />
        <Button
          size="XS"
          theme="blank"
          text={open ? m.hide() : "Show"}
          LeadingIcon={open ? CaretDownIcon : CaretUpIcon}
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        />
      </div>
      {open && <Preview />}
      <Modal open={settingsOpen} onClose={() => setSettingsOpen(false)} placement="fill">
        <div className="pointer-events-auto relative mx-auto h-dvh max-w-2xl overflow-y-auto bg-column text-ink md:h-auto md:max-h-[calc(100dvh-4rem)] md:rounded-2xl md:shadow-panel">
          <div className="sticky top-0 z-10 flex justify-end bg-column p-2">
            <Button
              size="XS"
              theme="blank"
              LeadingIcon={XIcon}
              aria-label={m.close()}
              onClick={() => setSettingsOpen(false)}
            />
          </div>
          <div className="space-y-5 px-4 pb-6 md:px-8 md:pb-8">
            <SettingsAppearanceRoute />
          </div>
        </div>
      </Modal>
    </Case>
  );
}
