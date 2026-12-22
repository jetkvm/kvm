import { ArrowDownIcon } from "@phosphor-icons/react/ArrowDown";
import { ArrowSquareOutIcon } from "@phosphor-icons/react/ArrowSquareOut";
import { ArrowUpIcon } from "@phosphor-icons/react/ArrowUp";
import { PencilSimpleIcon } from "@phosphor-icons/react/PencilSimple";
import { PlusIcon } from "@phosphor-icons/react/Plus";
import { SlidersHorizontalIcon } from "@phosphor-icons/react/SlidersHorizontal";
import { TerminalIcon } from "@phosphor-icons/react/Terminal";
import { TrashIcon } from "@phosphor-icons/react/Trash";
import { type ReactNode, useEffect, useEffectEvent, useRef, useState } from "react";

import { useRTCStore, useUiStore, useTerminalStore } from "@/hooks/stores";
import { isOnDevice } from "@/main";
import notifications from "@/notifications";
import { Button } from "@components/Button";
import { InputFieldWithLabel } from "@components/InputField";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";

interface Terminator {
  label: string;
  value: string;
}

interface QuickButton {
  id: string;
  label: string;
  command: string;
  terminator: Terminator;
  sort: number;
}

interface SerialSettings {
  baudRate: number;
  dataBits: number;
  stopBits: string;
  parity: string;
  terminator: Terminator;
  hideSerialSettings: boolean;
  enableEcho: boolean;
  normalizeMode: string;
  normalizeLineEnd: string;
  tabRender: string;
  preserveANSI: boolean;
  showNLTag: boolean;
  buttons: QuickButton[];
  networkMode: "disabled" | "ser2net" | "web";
  ser2netPort: number;
  ser2netProtocol: "raw" | "rfc2217";
  networkMaxClients: number;
}

interface SerialNetworkStatus {
  mode: string;
  protocol?: string;
  running: boolean;
  listenAddress?: string;
  maxClients: number;
  clients: { transport: string; remote: string; connectedAt: string }[];
  error?: string;
}

const SERIAL_NETWORK_STATUS_POLL_MS = 3000;

// Ports the device already serves on; the device refuses them too.
const RESERVED_SER2NET_PORTS: Record<number, string> = {
  22: "SSH",
  80: "HTTP",
  443: "HTTPS",
  5900: "VNC",
};

type View = { name: "main" } | { name: "settings" } | { name: "command"; id?: string };

const terminatorOptions = [
  { label: "None", value: "" },
  { label: "CR (\\r)", value: "\r" },
  { label: "LF (\\n)", value: "\n" },
  { label: "CRLF (\\r\\n)", value: "\r\n" },
  { label: "LFCR (\\n\\r)", value: "\n\r" },
];

const lineFeed = terminatorOptions[2];

function terminatorOption(value: string) {
  return terminatorOptions.find(option => option.value === value) ?? terminatorOptions[0];
}

const controlHelp: Record<string, () => string> = {
  caret: m.serial_console_control_caret,
  names: m.serial_console_control_names,
  hex: m.serial_console_control_hex,
};

function frame({ dataBits, parity, stopBits }: SerialSettings) {
  return `${dataBits}${parity.charAt(0).toUpperCase()}${stopBits}`;
}

function ordered(buttons: QuickButton[]) {
  return buttons.map((button, sort) => ({ ...button, sort }));
}

export function SerialConsole({ footer }: { footer?: ReactNode }) {
  const { setTerminalType } = useUiStore();
  const { setTerminator } = useTerminalStore();
  const { send } = useJsonRpc();
  const channel = useRTCStore(state => state.rpcDataChannel);

  const [settings, setSettings] = useState<SerialSettings | null>(null);
  const [loadError, setLoadError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [view, setView] = useState<View>({ name: "main" });
  const [draftLabel, setDraftLabel] = useState("");
  const [draftCommand, setDraftCommand] = useState("");
  const [draftTerminator, setDraftTerminator] = useState<Terminator>(lineFeed);
  const [networkStatus, setNetworkStatus] = useState<SerialNetworkStatus | null>(null);
  const [portDraft, setPortDraft] = useState("2217");
  const [recovery, setRecovery] = useState(0);
  // Counts edits, so a recovery read that started before the latest one can't
  // replace it.
  const editCount = useRef(0);

  // Failsafe notifications can change send while an edit is in flight.
  // Reload only on a new channel or an explicit retry.
  const requestSettings = useEffectEvent((receive: (resp: JsonRpcResponse) => void) =>
    send("getSerialSettings", {}, receive),
  );

  useEffect(() => {
    let current = true;
    setSettings(null);
    setLoadError("");
    requestSettings(resp => {
      if (!current) return;
      if ("error" in resp) {
        setLoadError(
          m.serial_console_get_settings_error({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      const loaded = resp.result as SerialSettings;
      setSettings(loaded);
      setTerminator(loaded.terminator.value);
      setPortDraft(String(loaded.ser2netPort));
    }).then(sent => {
      if (current && !sent)
        setLoadError(m.serial_console_get_settings_error({ error: m.unknown_error() }));
    });
    return () => {
      current = false;
    };
  }, [channel, setTerminator, attempt]);

  // After the device refuses a save, show what it kept, not the refused value.
  useEffect(() => {
    if (recovery === 0) return;
    let current = true;
    const startedAtEdit = editCount.current;
    requestSettings(resp => {
      if (!current || "error" in resp) return;
      // Edited again while this read was in flight: it returned older state
      // than what is on screen.
      if (editCount.current !== startedAtEdit) return;
      const kept = resp.result as SerialSettings;
      setSettings(kept);
      setTerminator(kept.terminator.value);
      setPortDraft(String(kept.ser2netPort));
    });
    return () => {
      current = false;
    };
  }, [recovery, setTerminator]);

  const requestNetworkStatus = useEffectEvent((receive: (resp: JsonRpcResponse) => void) =>
    send("getSerialNetworkStatus", {}, receive),
  );

  // The status only matters on the settings page, where it is shown.
  const onSettingsPage = view.name === "settings";
  useEffect(() => {
    if (!onSettingsPage) return;
    let current = true;
    const refresh = () =>
      requestNetworkStatus(resp => {
        if (current && !("error" in resp)) setNetworkStatus(resp.result as SerialNetworkStatus);
      });
    refresh();
    const timer = setInterval(refresh, SERIAL_NETWORK_STATUS_POLL_MS);
    return () => {
      current = false;
      clearInterval(timer);
    };
  }, [channel, onSettingsPage]);

  const openConsole = (
    <Button
      size="SM"
      theme="primary"
      fullWidth
      LeadingIcon={TerminalIcon}
      text={m.serial_console_open_console()}
      onClick={() => setTerminalType("serial")}
    />
  );

  // Each edit saves the entire configuration, including quick commands.
  if (!settings) {
    return (
      <div className="space-y-4">
        <SettingsPageHeader
          title={m.extension_serial_console()}
          description={loadError || m.loading()}
          action={
            <Button
              size="XS"
              theme="light"
              text={m.retry()}
              onClick={() => setAttempt(n => n + 1)}
            />
          }
        />
        {openConsole}
        {footer}
      </div>
    );
  }

  const change = (key: keyof SerialSettings, value: unknown) => {
    editCount.current += 1;
    const next = { ...settings, [key]: value };
    send("setSerialSettings", { settings: next }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.serial_console_set_settings_error({
            settings: next,
            error: resp.error.data || m.unknown_error(),
          }),
        );
        setRecovery(n => n + 1);
      }
    });
    setSettings(next);
  };

  const commitPort = () => {
    const port = Number(portDraft);
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      setPortDraft(String(settings.ser2netPort));
      return;
    }
    const reservedBy = RESERVED_SER2NET_PORTS[port];
    if (reservedBy) {
      notifications.error(m.serial_console_network_port_reserved({ port, service: reservedBy }));
      setPortDraft(String(settings.ser2netPort));
      return;
    }
    if (port !== settings.ser2netPort) change("ser2netPort", port);
  };

  const deviceHost = isOnDevice ? window.location.hostname : "<device-ip>";
  const ser2netCommand =
    settings.ser2netProtocol === "rfc2217"
      ? `telnet ${deviceHost} ${settings.ser2netPort}`
      : `socat -,raw,echo=0 tcp:${deviceHost}:${settings.ser2netPort}`;

  const sendCommand = (button: QuickButton) => {
    const command = button.command + button.terminator.value;
    send("sendCustomCommand", { command }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.serial_console_send_custom_command({
            command,
            error: resp.error.data || m.unknown_error(),
          }),
        );
      }
    });
  };

  const openCommand = (button?: QuickButton) => {
    setDraftLabel(button?.label ?? "");
    setDraftCommand(button?.command ?? "");
    setDraftTerminator(button?.terminator ?? lineFeed);
    setView({ name: "command", id: button?.id });
  };

  const saveButtons = (buttons: QuickButton[]) => {
    change("buttons", ordered(buttons));
    setView({ name: "main" });
  };

  const move = (id: string, by: -1 | 1) => {
    const buttons = [...settings.buttons];
    const from = buttons.findIndex(button => button.id === id);
    const to = from + by;
    if (from < 0 || to < 0 || to >= buttons.length) return;
    [buttons[from], buttons[to]] = [buttons[to], buttons[from]];
    saveButtons(buttons);
  };

  const saveCommand = (id?: string) => {
    if (!draftCommand) {
      notifications.error(m.serial_console_command_empty_error());
      return;
    }
    const draft = {
      label: draftLabel.trim() || m.serial_console_command_unnamed(),
      command: draftCommand,
      terminator: draftTerminator,
    };
    saveButtons(
      id
        ? settings.buttons.map(button => (button.id === id ? { ...button, ...draft } : button))
        : [
            ...settings.buttons,
            {
              ...draft,
              id: `b_${Math.random().toString(36).slice(2, 10)}`,
              sort: settings.buttons.length,
            },
          ],
    );
  };

  if (view.name === "settings") {
    return (
      <div className="space-y-4">
        <SettingsPageHeader
          key="settings"
          title={m.serial_console_settings_title()}
          onBack={() => setView({ name: "main" })}
        />

        <SettingsSection title={m.serial_console_section_connection()}>
          <div className="grid grid-cols-2 gap-3">
            <Select
              size="SM"
              fullWidth
              label={m.serial_console_baud_rate()}
              options={["1200", "2400", "4800", "9600", "19200", "38400", "57600", "115200"].map(
                rate => ({ label: rate, value: rate }),
              )}
              value={settings.baudRate.toString()}
              onChange={next => change("baudRate", Number(next))}
            />
            <Select
              size="SM"
              fullWidth
              label={m.serial_console_data_bits()}
              options={[
                { label: "8", value: "8" },
                { label: "7", value: "7" },
              ]}
              value={settings.dataBits.toString()}
              onChange={next => change("dataBits", Number(next))}
            />
            <Select
              size="SM"
              fullWidth
              label={m.serial_console_parity()}
              options={[
                { label: m.serial_console_parity_none(), value: "none" },
                { label: m.serial_console_parity_even(), value: "even" },
                { label: m.serial_console_parity_odd(), value: "odd" },
                { label: m.serial_console_parity_mark(), value: "mark" },
                { label: m.serial_console_parity_space(), value: "space" },
              ]}
              value={settings.parity}
              onChange={next => change("parity", next)}
            />
            <Select
              size="SM"
              fullWidth
              label={m.serial_console_stop_bits()}
              options={[
                { label: "1", value: "1" },
                { label: "1.5", value: "1.5" },
                { label: "2", value: "2" },
              ]}
              value={settings.stopBits}
              onChange={next => change("stopBits", next)}
            />
          </div>
        </SettingsSection>

        <SettingsSection title={m.serial_console_section_sending()}>
          <SettingsItem
            size="SM"
            title={m.serial_console_line_ending()}
            description={m.serial_console_line_ending_explanation()}
          >
            <Select
              size="SM"
              aria-label={m.serial_console_line_ending()}
              options={terminatorOptions}
              value={settings.terminator.value}
              onChange={next => {
                change("terminator", terminatorOption(next));
                setTerminator(next);
              }}
            />
          </SettingsItem>
          <SettingsItem
            size="SM"
            title={m.serial_console_local_echo()}
            description={m.serial_console_local_echo_description()}
          >
            <Switch
              checked={settings.enableEcho}
              onChange={e => change("enableEcho", e.target.checked)}
            />
          </SettingsItem>
        </SettingsSection>

        <SettingsSection title={m.serial_console_section_display()}>
          <div className="grid grid-cols-2 gap-3">
            <div className="col-span-2">
              <Select
                size="SM"
                fullWidth
                label={m.serial_console_normalization_mode()}
                description={controlHelp[settings.normalizeMode]?.()}
                options={[
                  { label: "Caret", value: "caret" },
                  { label: "Names", value: "names" },
                  { label: "Hex", value: "hex" },
                ]}
                value={settings.normalizeMode}
                onChange={next => change("normalizeMode", next)}
              />
            </div>
            <Select
              size="SM"
              fullWidth
              label={m.serial_console_crlf_handling()}
              options={[
                { label: "Keep", value: "keep" },
                { label: "LF", value: "lf" },
                { label: "CR", value: "cr" },
                { label: "CRLF", value: "crlf" },
                { label: "LFCR", value: "lfcr" },
              ]}
              value={settings.normalizeLineEnd}
              onChange={next => change("normalizeLineEnd", next)}
            />
            <Select
              size="SM"
              fullWidth
              label={m.serial_console_show_newline_tag()}
              options={[
                { label: m.serial_console_show_newline_tag_hide(), value: "hide" },
                { label: m.serial_console_show_newline_tag_show(), value: "show" },
              ]}
              value={settings.showNLTag ? "show" : "hide"}
              onChange={next => change("showNLTag", next === "show")}
            />
            <Select
              size="SM"
              fullWidth
              label={m.serial_console_preserve_ansi()}
              options={[
                { label: m.serial_console_preserve_ansi_strip(), value: "strip" },
                { label: m.serial_console_preserve_ansi_keep(), value: "keep" },
              ]}
              value={settings.preserveANSI ? "keep" : "strip"}
              onChange={next => change("preserveANSI", next === "keep")}
            />
            <InputFieldWithLabel
              size="SM"
              type="text"
              label={m.serial_console_tab_replacement()}
              placeholder={m.serial_console_tab_replacement_description()}
              value={settings.tabRender}
              onChange={e => change("tabRender", e.target.value)}
            />
          </div>
        </SettingsSection>

        <SettingsSection
          title={m.serial_console_network_access()}
          description={m.serial_console_network_access_description()}
        >
          <div className="grid grid-cols-2 gap-3">
            <Select
              size="SM"
              fullWidth
              label={m.serial_console_network_mode()}
              options={[
                { label: m.serial_console_network_mode_disabled(), value: "disabled" },
                { label: m.serial_console_network_mode_ser2net(), value: "ser2net" },
                { label: m.serial_console_network_mode_web(), value: "web" },
              ]}
              value={settings.networkMode}
              onChange={next => change("networkMode", next)}
            />
            {settings.networkMode !== "disabled" && (
              <Select
                size="SM"
                fullWidth
                label={m.serial_console_network_max_clients()}
                options={[1, 2, 3, 4, 5, 6, 7, 8].map(n => ({
                  label: String(n),
                  value: String(n),
                }))}
                value={String(settings.networkMaxClients)}
                onChange={next => change("networkMaxClients", Number(next))}
              />
            )}
            {settings.networkMode === "ser2net" && (
              <>
                <Select
                  size="SM"
                  fullWidth
                  label={m.serial_console_network_protocol()}
                  options={[
                    { label: m.serial_console_network_protocol_raw(), value: "raw" },
                    { label: m.serial_console_network_protocol_rfc2217(), value: "rfc2217" },
                  ]}
                  value={settings.ser2netProtocol}
                  onChange={next => change("ser2netProtocol", next)}
                />
                <InputFieldWithLabel
                  size="SM"
                  type="number"
                  min={1}
                  max={65535}
                  label={m.serial_console_network_port()}
                  value={portDraft}
                  onChange={e => setPortDraft(e.target.value)}
                  onBlur={commitPort}
                  onKeyDown={e => {
                    if (e.key === "Enter") commitPort();
                  }}
                />
              </>
            )}
          </div>
          {settings.networkMode === "ser2net" && (
            <div className="space-y-1 text-[13px] leading-5">
              <p className="text-ink-subtle">
                {m.serial_console_network_ser2net_hint({ command: ser2netCommand })}
              </p>
              <p className="text-danger-ink">{m.serial_console_network_ser2net_warning()}</p>
            </div>
          )}
          {settings.networkMode === "web" && (
            <div className="flex items-center justify-between gap-x-3">
              <p className="text-[13px] leading-5 text-ink-subtle">
                {m.serial_console_network_web_hint()}
              </p>
              {isOnDevice && (
                <Button
                  size="XS"
                  theme="light"
                  LeadingIcon={ArrowSquareOutIcon}
                  text={m.serial_console_network_open_web_console()}
                  onClick={() => window.open("/serial", "_blank", "noopener")}
                />
              )}
            </div>
          )}
          {settings.networkMode !== "disabled" && networkStatus && (
            <p className="text-[13px] leading-5 text-ink-subtle">
              {networkStatus.error
                ? m.serial_console_network_status_error({ error: networkStatus.error })
                : networkStatus.running
                  ? m.serial_console_network_status_running({
                      clients: networkStatus.clients.length,
                      max: networkStatus.maxClients,
                    })
                  : m.serial_console_network_status_stopped()}
            </p>
          )}
        </SettingsSection>
      </div>
    );
  }

  if (view.name === "command") {
    const { id } = view;
    const index = settings.buttons.findIndex(button => button.id === id);
    return (
      <div className="space-y-4">
        <SettingsPageHeader
          key="command"
          title={id ? m.serial_console_command_edit() : m.serial_console_command_new()}
          onBack={() => setView({ name: "main" })}
        />

        <div className="space-y-3 rounded-xl bg-surface p-4">
          <InputFieldWithLabel
            size="SM"
            type="text"
            label={m.serial_console_button_editor_label()}
            placeholder={m.serial_console_button_editor_label_placeholder()}
            value={draftLabel}
            onChange={e => setDraftLabel(e.target.value)}
          />
          <InputFieldWithLabel
            size="SM"
            type="text"
            className="font-mono"
            label={m.serial_console_button_editor_command()}
            placeholder={m.serial_console_button_editor_command_placeholder()}
            value={draftCommand}
            onChange={e => setDraftCommand(e.target.value)}
          />
          <Select
            size="SM"
            fullWidth
            label={m.serial_console_line_ending()}
            description={
              draftTerminator.value
                ? m.serial_console_button_editor_explanation({ terminator: draftTerminator.label })
                : undefined
            }
            options={terminatorOptions}
            value={draftTerminator.value}
            onChange={next => setDraftTerminator(terminatorOption(next))}
          />
        </div>

        <div className="flex items-center gap-x-2">
          {id && (
            <>
              <Button
                size="SM"
                theme="lightDanger"
                LeadingIcon={TrashIcon}
                text={m.serial_console_button_editor_delete()}
                onClick={() => saveButtons(settings.buttons.filter(button => button.id !== id))}
              />
              <Button
                size="SM"
                theme="light"
                LeadingIcon={ArrowUpIcon}
                aria-label={m.serial_console_button_editor_move_up()}
                disabled={index === 0}
                onClick={() => move(id, -1)}
              />
              <Button
                size="SM"
                theme="light"
                LeadingIcon={ArrowDownIcon}
                aria-label={m.serial_console_button_editor_move_down()}
                disabled={index === settings.buttons.length - 1}
                onClick={() => move(id, 1)}
              />
            </>
          )}
          <div className="ml-auto">
            <Button
              size="SM"
              theme="primary"
              text={m.serial_console_command_save()}
              onClick={() => saveCommand(id)}
            />
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="space-y-4">
      <SettingsPageHeader
        key="main"
        title={m.extension_serial_console()}
        description={m.serial_console_summary({
          baudRate: settings.baudRate,
          frame: frame(settings),
        })}
        action={
          <Button
            size="XS"
            theme="blank"
            LeadingIcon={SlidersHorizontalIcon}
            text={m.serial_console_settings()}
            onClick={() => setView({ name: "settings" })}
          />
        }
      />

      {openConsole}

      <SettingsSection
        title={m.serial_console_commands()}
        action={{
          text: m.serial_console_add_button(),
          LeadingIcon: PlusIcon,
          onClick: () => openCommand(),
        }}
      >
        {settings.buttons.length === 0 && (
          <p className="text-[13px] leading-5 text-ink-subtle">
            {m.serial_console_commands_empty()}
          </p>
        )}
        {settings.buttons.map(button => (
          <div key={button.id} className="flex items-center gap-x-1.5">
            <div className="min-w-0 flex-1">
              <p className="truncate text-[13px] leading-5 font-medium text-ink">{button.label}</p>
              <p className="truncate font-mono text-xs leading-4 text-ink-subtle">
                {button.command}
              </p>
            </div>
            <Button
              size="XS"
              theme="blank"
              LeadingIcon={PencilSimpleIcon}
              aria-label={m.serial_console_command_edit_named({ label: button.label })}
              onClick={() => openCommand(button)}
            />
            <Button
              size="XS"
              theme="light"
              text={m.serial_console_command_send()}
              onClick={() => sendCommand(button)}
            />
          </div>
        ))}
      </SettingsSection>

      {footer}
    </div>
  );
}
