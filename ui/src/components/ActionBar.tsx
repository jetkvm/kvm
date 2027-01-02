import { AltArrowDownIcon } from "@solar-icons/react/linear/alt-arrow-down";
import { ClipboardTextIcon } from "@solar-icons/react/linear/clipboard-text";
import { CodeSquareIcon } from "@solar-icons/react/linear/code-square";
import { KeyboardIcon } from "@solar-icons/react/linear/keyboard";
import { MaximizeIcon } from "@solar-icons/react/linear/maximize";
import { MenuDotsIcon } from "@solar-icons/react/linear/menu-dots";
import { MonitorIcon } from "@solar-icons/react/linear/monitor";
import { PlugCircleIcon } from "@solar-icons/react/linear/plug-circle";
import { PowerIcon } from "@solar-icons/react/linear/power";
import { Pulse2Icon } from "@solar-icons/react/linear/pulse-2";
import { SettingsIcon } from "@solar-icons/react/linear/settings";
import { SsdRoundIcon } from "@solar-icons/react/linear/ssd-round";
import { TextSelectionIcon } from "@solar-icons/react/linear/text-selection";
import { VolumeCrossIcon } from "@solar-icons/react/linear/volume-cross";
import { VolumeLoudIcon } from "@solar-icons/react/linear/volume-loud";
import { type FC, type ReactNode, useEffect, useLayoutEffect, useRef, useState } from "react";

import { cx } from "@/cva.config";
import notifications from "@/notifications";
import { callJsonRpc } from "@/utils/jsonrpc";
import { Button } from "@components/Button";
import Container from "@components/Container";
import { McpIcon } from "@components/Icons";
import { Menu, type MenuTriggerProps } from "@components/Menu";
import { Popover, type PopoverTriggerProps } from "@components/Popover";
import ExtensionPopover from "@components/popovers/ExtensionPopover";
import HostMediaPopover from "@components/popovers/HostMediaPopover";
import MountPopover from "@components/popovers/MountPopover";
import PasteModal from "@components/popovers/PasteModal";
import WakeOnLanModal from "@components/popovers/WakeOnLan/Index";
import {
  AvailableTerminalTypes,
  useAgentStore,
  useHidStore,
  useMountMediaStore,
  useCapability,
  useSettingsStore,
  useUiStore,
  useVideoStore,
} from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { useHostMediaStore } from "@hooks/useHostMedia";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { m } from "@localizations/messages.js";

type Group = "keyboard" | "media" | "power" | "terminal";

interface Item {
  id: string;
  label: string;
  icon: FC<{ className?: string }>;
  panel?: ReactNode;
  onClick?: () => void;
  disabled?: boolean;
  pressed?: boolean;
  description?: string;
  signal?: "on" | "live";
  testId?: string;
  children?: Action[];
}

interface Action extends Item {
  group: Group;
  priority: number;
}

interface BarState {
  openId: string | null;
  open: (id: string | null) => void;
  menu: (shown: boolean) => void;
}

const GAP = 8;
const PAD = 3;
const LABEL_FROM = 600;
const iconSize = "[&_svg]:size-[18px]";

function Caret() {
  return <AltArrowDownIcon className="size-3! shrink-0 text-ink-subtle" />;
}

function Tile({ children }: { children: ReactNode }) {
  return (
    <div
      className="inline-flex shrink-0 items-center rounded-lg bg-surface"
      style={{ padding: PAD }}
    >
      {children}
    </div>
  );
}

function clusters(actions: Action[]) {
  const groups: Action[][] = [];
  for (const action of actions) {
    const last = groups.at(-1);
    if (last && last[0].group === action.group) last.push(action);
    else groups.push([action]);
  }
  return groups;
}

function Hint({
  lit,
  signal,
  tip,
  end,
  children,
}: {
  lit: boolean;
  signal?: Item["signal"];
  tip?: string;
  end?: boolean;
  children: ReactNode;
}) {
  return (
    <span
      className={cx(
        "group/tip relative inline-flex shrink-0 rounded-md [&_button]:flex",
        iconSize,
        lit && "bg-accent/10 [&_button_*]:text-accent-ink",
      )}
    >
      {children}
      {signal && (
        <span
          aria-hidden
          className={cx(
            "pointer-events-none absolute top-1 right-1 size-1.5 rounded-full",
            signal === "live" ? "bg-danger" : "bg-accent",
          )}
        />
      )}
      {tip && (
        <span
          role="tooltip"
          className={cx(
            "pointer-events-none absolute top-full z-20 mt-2 rounded-md bg-ink px-2 py-1",
            end ? "right-0" : "left-1/2 -translate-x-1/2",
            "w-max max-w-64 text-[11px] leading-4 font-medium text-canvas opacity-0 transition-opacity duration-100",
            "group-hover/tip:opacity-100 group-hover/tip:delay-300 group-has-focus-visible/tip:opacity-100",
          )}
        >
          {tip}
        </span>
      )}
    </span>
  );
}

function ActionButton({
  action,
  label,
  end,
  bar,
}: {
  action: Item;
  label: boolean;
  end?: boolean;
  bar: BarState;
}) {
  const open = bar.openId === action.id;
  const button = (props?: PopoverTriggerProps | MenuTriggerProps) => (
    <Button
      {...props}
      size="XS"
      theme="blank"
      text={label ? action.label : undefined}
      aria-label={label ? undefined : action.label}
      aria-pressed={action.pressed}
      aria-description={action.description}
      data-testid={action.testId}
      disabled={action.disabled}
      LeadingIcon={action.icon}
      TrailingIcon={action.children ? Caret : undefined}
      onClick={props?.onClick ?? action.onClick}
    />
  );

  return (
    <Hint
      lit={open || !!action.pressed}
      signal={action.signal}
      tip={action.description ?? (label || open ? undefined : action.label)}
      end={end}
    >
      {action.children ? (
        <Menu
          label={action.label}
          onOpenChange={bar.menu}
          items={action.children.map(child => ({
            id: child.id,
            label: child.label,
            icon: child.icon,
            onSelect: () => child.onClick?.(),
          }))}
          trigger={button}
        />
      ) : action.panel ? (
        <Popover
          label={action.label}
          open={open}
          onOpenChange={next => bar.open(next ? action.id : null)}
          trigger={button}
        >
          {action.panel}
        </Popover>
      ) : (
        button()
      )}
    </Hint>
  );
}

function More({ actions, bar }: { actions: Action[]; bar: BarState }) {
  const flat = actions.flatMap(action => action.children ?? [action]);
  const opened = flat.find(action => action.panel && action.id === bar.openId);
  const sections: Record<Group, string> = {
    keyboard: m.action_bar_group_keyboard(),
    media: m.action_bar_group_media(),
    power: m.action_bar_group_power(),
    terminal: m.action_bar_terminal(),
  };

  return (
    <Hint
      lit={!!opened}
      signal={flat.find(action => action.signal)?.signal}
      tip={opened ? undefined : m.action_bar_more()}
    >
      <Popover
        label={opened?.label ?? m.action_bar_more()}
        open={!!opened}
        onOpenChange={next => {
          if (!next) bar.open(null);
        }}
        trigger={({ ref }) => (
          <Menu
            label={m.action_bar_more()}
            align="end"
            anchorRef={ref}
            onOpenChange={bar.menu}
            items={flat.map(action => ({
              id: action.id,
              label: action.label,
              description: action.description,
              section: sections[action.group],
              icon: action.icon,
              signal: action.signal,
              disabled: action.disabled,
              onSelect: () => (action.panel ? bar.open(action.id) : action.onClick?.()),
            }))}
            trigger={props => (
              <Button
                {...props}
                size="XS"
                theme="blank"
                LeadingIcon={MenuDotsIcon}
                aria-label={m.action_bar_more()}
              />
            )}
          />
        )}
      >
        {opened?.panel}
      </Popover>
    </Hint>
  );
}

export default function Actionbar({
  requestFullscreen,
  disabled,
  lead,
  trail,
}: {
  requestFullscreen: () => Promise<void>;
  disabled?: boolean;
  lead?: ReactNode;
  trail?: ReactNode;
}) {
  const { navigateTo } = useDeviceUiNavigation();
  const isVirtualKeyboardEnabled = useHidStore(state => state.isVirtualKeyboardEnabled);
  const setVirtualKeyboardEnabled = useHidStore(state => state.setVirtualKeyboardEnabled);
  const isPhone = usePhoneLayout();
  const {
    setDisableVideoFocusTrap,
    terminalType,
    setTerminalType,
    connectionStatsOpen,
    setConnectionStatsOpen,
    isOcrMode,
    setOcrMode,
    pendingPasteText,
  } = useUiStore();
  const { remoteVirtualMediaState } = useMountMediaStore();
  const { width: videoWidth, height: videoHeight } = useVideoStore();
  const { developerMode } = useSettingsStore();
  const kvmTerminal = useCapability("shell") && developerMode;
  const extensions = useCapability("extensions");
  const osServices = useCapability("os_services");
  const guestTerminal = useVideoStore(state => state.guestTerminal) && osServices;
  const hostMediaSharing = useHostMediaStore(s => !!s.camera || !!s.microphone);
  const speakerSound = useHostMediaStore(s => s.speakerSound);
  const apiEnabled = useAgentStore(state => state.apiEnabled);
  const mcpEnabled = useAgentStore(state => state.mcpEnabled);
  const [changingMcp, setChangingMcp] = useState(false);

  const toggleMcp = async () => {
    if (!apiEnabled || mcpEnabled === undefined || changingMcp) return;
    setChangingMcp(true);
    try {
      // The device announces the saved state through apiAccessState.
      const { error } = await callJsonRpc({
        method: "setMcpEnabled",
        params: { enabled: !mcpEnabled },
      });
      if (error)
        notifications.error(
          typeof error.data === "string" && error.data ? error.data : error.message,
        );
    } catch (error) {
      notifications.error(error instanceof Error ? error.message : String(error));
    } finally {
      setChangingMcp(false);
    }
  };

  const strip = useRef<HTMLDivElement>(null);
  const ruler = useRef<HTMLDivElement>(null);
  const [openId, setOpenId] = useState<string | null>(null);
  const bar: BarState = {
    openId,
    open: id => {
      setOpenId(id);
      setDisableVideoFocusTrap(id !== null);
    },
    menu: shown => {
      if (shown) setOpenId(null);
      setDisableVideoFocusTrap(shown || openId !== null);
    },
  };

  useEffect(() => {
    if (pendingPasteText === null) return;
    setOpenId("paste");
    setDisableVideoFocusTrap(true);
  }, [pendingPasteText, setDisableVideoFocusTrap]);

  const terminal = (
    id: string,
    type: AvailableTerminalTypes,
    label: string,
    icon: Item["icon"],
  ): Action => ({
    id,
    label,
    icon,
    group: "terminal",
    priority: 9,
    onClick: () => setTerminalType(terminalType === type ? "none" : type),
  });
  const terminals = [
    kvmTerminal && terminal("terminal-kvm", "kvm", m.kvm_terminal(), CodeSquareIcon),
    guestTerminal &&
      terminal("terminal-computer", "guest", m.action_bar_computer_terminal(), MonitorIcon),
  ].filter(action => !!action);

  const candidates: (Action | false)[] = [
    {
      id: "paste",
      label: m.paste_text(),
      icon: ClipboardTextIcon,
      group: "keyboard",
      priority: 1,
      panel: <PasteModal />,
    },
    {
      id: "copy",
      label: m.action_bar_copy_text(),
      icon: TextSelectionIcon,
      group: "keyboard",
      priority: 7,
      disabled: videoWidth === 0 || videoHeight === 0,
      onClick: () => setOcrMode(!isOcrMode),
    },
    !isPhone && {
      id: "keyboard",
      label: m.action_bar_virtual_keyboard(),
      icon: KeyboardIcon,
      group: "keyboard",
      priority: 5,
      onClick: () => setVirtualKeyboardEnabled(!isVirtualKeyboardEnabled),
    },
    mcpEnabled !== undefined && {
      id: "mcp",
      label: mcpEnabled ? m.action_bar_mcp_on() : m.action_bar_mcp_off(),
      description: !apiEnabled
        ? m.action_bar_mcp_locked({ settings: m.action_bar_settings() })
        : mcpEnabled
          ? m.action_bar_mcp_disable()
          : m.action_bar_mcp_enable(),
      icon: McpIcon,
      group: "keyboard",
      priority: 3,
      pressed: mcpEnabled,
      disabled: !apiEnabled || changingMcp,
      onClick: toggleMcp,
      testId: "action-bar-mcp",
    },
    {
      id: "media",
      label: m.action_bar_virtual_media(),
      icon: SsdRoundIcon,
      group: "media",
      priority: 2,
      panel: <MountPopover />,
      signal: remoteVirtualMediaState ? "on" : undefined,
    },
    {
      id: "host-media",
      label: m.action_bar_host_media(),
      icon: speakerSound === false ? VolumeCrossIcon : VolumeLoudIcon,
      group: "media",
      priority: 4,
      panel: <HostMediaPopover />,
      signal: hostMediaSharing ? "live" : undefined,
      testId: "action-bar-host-media",
    },
    {
      id: "wake",
      label: m.action_bar_wake_on_lan(),
      icon: PowerIcon,
      group: "power",
      priority: 6,
      panel: <WakeOnLanModal />,
    },
    extensions && {
      id: "extension",
      label: m.action_bar_extension(),
      icon: PlugCircleIcon,
      group: "power",
      priority: 8,
      panel: <ExtensionPopover />,
    },
    terminals.length === 1 && terminals[0],
    terminals.length > 1 && {
      id: "terminal",
      label: m.action_bar_terminal(),
      icon: CodeSquareIcon,
      group: "terminal",
      priority: 9,
      children: terminals,
    },
  ];
  const left = candidates.filter(action => action !== false);

  const quiet: Item[] = [
    {
      id: "stats",
      label: m.action_bar_connection_stats(),
      icon: Pulse2Icon,
      onClick: () => setConnectionStatsOpen(!connectionStatsOpen),
    },
    {
      id: "settings",
      label: m.action_bar_settings(),
      icon: SettingsIcon,
      onClick: () => {
        setDisableVideoFocusTrap(true);
        navigateTo("/settings");
      },
    },
  ];
  const fullscreen: Item | null = isPhone
    ? null
    : {
        id: "fullscreen",
        label: m.action_bar_fullscreen(),
        icon: MaximizeIcon,
        onClick: () => requestFullscreen(),
      };
  const right = fullscreen ? [...quiet, fullscreen] : quiet;

  const latest = useRef({ left, quiet: quiet.length, alone: !!fullscreen });
  latest.current = { left, quiet: quiet.length, alone: !!fullscreen };
  const ids = [...left, ...right].map(action => action.id).join();
  const [layout, setLayout] = useState({ shown: ids, quiet: true, loud: true });

  useLayoutEffect(() => {
    const element = strip.current;
    const cells = ruler.current;
    if (!element || !cells) return;

    const fit = () => {
      const { left: list, quiet: count, alone } = latest.current;
      const widths = Array.from(cells.children, cell => (cell as HTMLElement).offsetWidth);
      const icon = widths[list.length];
      const labelled = widths.slice(list.length + 1);
      const space = element.clientWidth;
      const loud = space >= LABEL_FROM;
      const tile = (sizes: number[]) => sizes.reduce((sum, size) => sum + size, 2 * PAD);
      const row = (tiles: number[]) =>
        tiles.reduce((sum, size) => sum + size, (tiles.length - 1) * GAP);
      const cost = (keep: Action[], more: boolean) => {
        const tiles = clusters(keep).map(group =>
          tile(group.map(action => widths[list.indexOf(action)])),
        );
        if (more) tiles.push(tile([icon]));
        return row(tiles);
      };
      const side = (labels: boolean) => {
        const tiles = [tile(labelled.slice(0, count).map(size => (labels ? size : icon)))];
        if (alone) tiles.push(tile([loud ? labelled[count] : icon]));
        return row(tiles);
      };
      const ranked = [...list].sort((a, b) => a.priority - b.priority);

      if (cost(list, false) + GAP + side(true) <= space) {
        setLayout({ shown: list.map(action => action.id).join(), quiet: true, loud });
        return;
      }
      let keep = list;
      for (let kept = list.length; kept >= 0; kept--) {
        const stay = new Set(ranked.slice(0, kept));
        keep = list.filter(action => stay.has(action));
        if (cost(keep, kept < list.length) + GAP + side(false) <= space) break;
      }
      setLayout({ shown: keep.map(action => action.id).join(), quiet: false, loud });
    };

    fit();
    const observer = new ResizeObserver(fit);
    observer.observe(element);
    observer.observe(cells);
    return () => observer.disconnect();
  }, [ids]);

  const visible = layout.shown.split(",");
  const groups = clusters(left.filter(action => visible.includes(action.id)));
  const inMenu = left.filter(action => !visible.includes(action.id));

  return (
    <Container className={cx("@container border-b border-line bg-column", isPhone && "px-2")}>
      <div className="flex h-[53px] items-center gap-x-4">
        {lead && (
          <div className="-mr-1 flex shrink-0 items-center gap-x-3 after:h-4 after:w-px after:bg-line-strong">
            {lead}
          </div>
        )}
        <fieldset disabled={disabled} className="contents">
          <div
            ref={strip}
            onKeyUp={e => e.stopPropagation()}
            onKeyDown={e => e.stopPropagation()}
            className="flex min-w-0 flex-1 items-center gap-x-2"
          >
            <div aria-hidden inert className="absolute size-0 overflow-hidden">
              <div ref={ruler} className="flex w-max">
                {left.map(action => (
                  <span key={action.id} className={cx("shrink-0", iconSize)}>
                    <Button
                      size="XS"
                      theme="blank"
                      text={action.label}
                      LeadingIcon={action.icon}
                      TrailingIcon={action.children ? Caret : undefined}
                    />
                  </span>
                ))}
                <span className={cx("shrink-0", iconSize)}>
                  <Button size="XS" theme="blank" LeadingIcon={MenuDotsIcon} />
                </span>
                {right.map(action => (
                  <span key={action.id} className={cx("shrink-0", iconSize)}>
                    <Button size="XS" theme="blank" text={action.label} LeadingIcon={action.icon} />
                  </span>
                ))}
              </div>
            </div>
            <div className="flex min-w-0 flex-1 items-center gap-x-2">
              {groups.map(group => (
                <Tile key={group[0].group}>
                  {group.map(action => (
                    <ActionButton key={action.id} action={action} label bar={bar} />
                  ))}
                </Tile>
              ))}
              {inMenu.length > 0 && (
                <Tile>
                  <More actions={inMenu} bar={bar} />
                </Tile>
              )}
            </div>
            <Tile>
              {quiet.map(action => (
                <ActionButton key={action.id} action={action} label={layout.quiet} end bar={bar} />
              ))}
            </Tile>
            {fullscreen && (
              <Tile>
                <ActionButton action={fullscreen} label={layout.loud} end bar={bar} />
              </Tile>
            )}
          </div>
        </fieldset>
        {trail && (
          <div className="-ml-1 flex shrink-0 items-center gap-x-3 before:h-4 before:w-px before:bg-line-strong empty:hidden">
            {trail}
          </div>
        )}
      </div>
    </Container>
  );
}
