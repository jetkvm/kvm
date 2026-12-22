import { ArrowLeftIcon } from "@phosphor-icons/react/ArrowLeft";
import { CaretLeftIcon } from "@phosphor-icons/react/CaretLeft";
import { GlobeHemisphereWestIcon } from "@phosphor-icons/react/GlobeHemisphereWest";
import { XIcon } from "@phosphor-icons/react/X";
import { KeyboardIcon as KeyboardOpenIcon } from "@solar-icons/react/bold-duotone/keyboard";
import { MonitorIcon as VideoOpenIcon } from "@solar-icons/react/bold-duotone/monitor";
import { WindowFrameIcon as OsServicesOpenIcon } from "@solar-icons/react/bold-duotone/window-frame";
import { BugIcon as DeveloperOpenIcon } from "@solar-icons/react/bold/bug";
import { Code2Icon as AgentsOpenIcon } from "@solar-icons/react/bold/code-2";
import { GlobalIcon as NetworkOpenIcon } from "@solar-icons/react/bold/global";
import { LockIcon as AccessOpenIcon } from "@solar-icons/react/bold/lock";
import { MonitorSmartphoneIcon as VncOpenIcon } from "@solar-icons/react/bold/monitor-smartphone";
import { StationMinimalisticIcon as MqttOpenIcon } from "@solar-icons/react/bold/station-minimalistic";
import { Sun2Icon as HardwareOpenIcon } from "@solar-icons/react/bold/sun-2";
import { UsbIcon as UsbOpenIcon } from "@solar-icons/react/bold/usb";
import { BugIcon as DeveloperIcon } from "@solar-icons/react/linear/bug";
import { Code2Icon as AgentsIcon } from "@solar-icons/react/linear/code-2";
import { CommandIcon as MacrosIcon } from "@solar-icons/react/linear/command";
import { ContrastIcon as AppearanceIcon } from "@solar-icons/react/linear/contrast";
import { GlobalIcon as NetworkIcon } from "@solar-icons/react/linear/global";
import { KeyboardIcon } from "@solar-icons/react/linear/keyboard";
import { LockIcon as AccessIcon } from "@solar-icons/react/linear/lock";
import { MonitorIcon as VideoIcon } from "@solar-icons/react/linear/monitor";
import { MonitorSmartphoneIcon as VncIcon } from "@solar-icons/react/linear/monitor-smartphone";
import { StationMinimalisticIcon as MqttIcon } from "@solar-icons/react/linear/station-minimalistic";
import { Sun2Icon as HardwareIcon } from "@solar-icons/react/linear/sun-2";
import { UsbIcon } from "@solar-icons/react/linear/usb";
import { WindowFrameIcon as OsServicesIcon } from "@solar-icons/react/linear/window-frame";
import { useCallback, useEffect, useRef, useState } from "react";
import { Link, Navigate, Outlet, useLocation } from "react-router";
import { useMediaQuery } from "usehooks-ts";

import { cx } from "@/cva.config";
import DeviceImage from "@assets/jetkvm-device-still.webp";
import { LinkButton } from "@components/Button";
import { FailsafeModeBanner } from "@components/FailSafeModeBanner";
import { JetKVMMarkIcon } from "@components/Icons";
import { remoteAccessProviders } from "@components/RemoteAccessProviders";
import { SettingsPageIconContext } from "@components/SettingsPageheader";
import { type SettingsPanelLink, SettingsPanelsContext } from "@components/SettingsPanels";
import {
  type SettingsDestination,
  SettingsDestinationTile,
  SettingsSidebar,
} from "@components/SettingsSidebar";
import {
  type VncState,
  useDeviceStore,
  useUiStore,
  useFailsafeModeStore,
  useCapability,
  useUpdateStore,
} from "@hooks/stores";
import { useVncState } from "@hooks/useVncState";
import { m } from "@localizations/messages.js";

function CloseIcon({ className }: { className: string | undefined }) {
  return <XIcon className={className} weight="bold" />;
}

function BackIcon({ className }: { className: string | undefined }) {
  return <CaretLeftIcon className={className} weight="bold" />;
}

function vncStatus(state: VncState) {
  if (!state.enabled) return state.vncPassword ? m.wireguard_status_off() : undefined;
  if (state.error) return m.vnc_status_failed();
  return state.viewers.length > 0 ? m.vnc_status_in_use() : m.vnc_status_on();
}

export default function SettingsRoute() {
  const location = useLocation();
  const isWide = useMediaQuery("(min-width: 48rem)");
  const { setDisableVideoFocusTrap } = useUiStore();
  const { isFailsafeMode, reason: failsafeReason } = useFailsafeModeStore();
  const isNativeDisabled = isFailsafeMode && failsafeReason === "native";
  const vnc = useVncState();
  const osServices = useCapability("os_services");
  const appVersion = useDeviceStore(state => state.appVersion);
  const updateAvailable = useUpdateStore(state => state.updateAvailable);
  const contentRef = useRef<HTMLDivElement>(null);
  const section = location.pathname.split("/settings/")[1]?.replace(/\/$/, "") ?? "";
  const [panels, setPanels] = useState<Record<string, SettingsPanelLink[]>>({});
  const announcePanels = useCallback(
    (links: SettingsPanelLink[]) => {
      if (links.length === 0) return;
      setPanels(current =>
        JSON.stringify(current[section]) === JSON.stringify(links)
          ? current
          : { ...current, [section]: links },
      );
    },
    [section],
  );

  useEffect(() => {
    const timer = setTimeout(() => setDisableVideoFocusTrap(true), 500);
    return () => {
      clearTimeout(timer);
      setDisableVideoFocusTrap(false);
    };
  }, [setDisableVideoFocusTrap]);

  useEffect(() => {
    contentRef.current?.scrollTo({ top: 0 });
  }, [location.pathname, location.search]);

  const remoteAccess = {
    to: "access/remote",
    label: m.remote_access_title(),
    icon: GlobeHemisphereWestIcon,
  };
  const provider = remoteAccessProviders().find(item => item.to === section);
  const clusters: SettingsDestination[][] = [
    [
      {
        to: "general",
        label: m.settings_this_jetkvm(),
        icon: JetKVMMarkIcon,
        image: DeviceImage,
        detail: appVersion ? m.settings_version({ version: appVersion }) : undefined,
        notice: updateAvailable ? m.general_update_available_title() : undefined,
      },
    ],
    [
      {
        to: "video",
        label: m.settings_video(),
        icon: VideoIcon,
        openIcon: VideoOpenIcon,
        disabled: isNativeDisabled,
      },
      {
        to: "input",
        label: m.settings_keyboard_and_mouse(),
        icon: KeyboardIcon,
        openIcon: KeyboardOpenIcon,
      },
      { to: "macros", label: m.settings_keyboard_macros(), icon: MacrosIcon },
      {
        to: "usb",
        label: m.usb(),
        icon: UsbIcon,
        openIcon: UsbOpenIcon,
        disabled: isNativeDisabled,
      },
      ...(osServices
        ? [
            {
              to: "os-services",
              label: m.settings_os_services(),
              icon: OsServicesIcon,
              openIcon: OsServicesOpenIcon,
            },
          ]
        : []),
    ],
    [
      { to: "access", label: m.settings_access(), icon: AccessIcon, openIcon: AccessOpenIcon },
      remoteAccess,
      ...(vnc.state
        ? [
            {
              to: "access/vnc",
              label: m.vnc_title(),
              icon: VncIcon,
              openIcon: VncOpenIcon,
              detail: vncStatus(vnc.state),
            },
          ]
        : []),
      {
        to: "access/agents",
        label: "Agents and API",
        icon: AgentsIcon,
        openIcon: AgentsOpenIcon,
      },
      { to: "mqtt", label: m.settings_mqtt(), icon: MqttIcon, openIcon: MqttOpenIcon },
    ],
    [
      { to: "network", label: m.settings_network(), icon: NetworkIcon, openIcon: NetworkOpenIcon },
      {
        to: "hardware",
        label: m.settings_screen_and_power(),
        icon: HardwareIcon,
        openIcon: HardwareOpenIcon,
        disabled: isNativeDisabled,
      },
      { to: "appearance", label: m.settings_appearance(), icon: AppearanceIcon },
      {
        to: "developer",
        label: m.settings_developer(),
        icon: DeveloperIcon,
        openIcon: DeveloperOpenIcon,
      },
    ],
  ];

  const atMenu = section === "";

  if (atMenu && isWide) return <Navigate to="general" replace />;

  const close = (size: "XS" | "SM") => (
    <LinkButton to=".." size={size} theme="blank" LeadingIcon={CloseIcon} aria-label={m.close()} />
  );

  const active =
    provider ??
    clusters
      .flat()
      .filter(destination => section === destination.to || section.startsWith(`${destination.to}/`))
      .sort((a, b) => b.to.length - a.to.length)[0];

  return (
    <div className="pointer-events-auto relative mx-auto flex h-dvh w-full max-w-[920px] overflow-hidden bg-column text-left text-ink md:h-[min(860px,calc(100dvh-4rem))] md:rounded-2xl md:shadow-panel">
      <nav
        aria-label={m.action_bar_settings()}
        className={cx(
          "w-full shrink-0 flex-col overflow-y-auto bg-surface select-none md:flex md:w-[232px] md:border-r md:border-line",
          atMenu ? "flex" : "hidden",
        )}
      >
        <div className="flex h-14 shrink-0 items-center justify-between pr-3 pl-5">
          <h2 className="text-[17px] leading-6 font-semibold tracking-[-0.01em] md:text-base">
            {m.action_bar_settings()}
          </h2>
          <div className="md:hidden">{close("SM")}</div>
        </div>

        <SettingsSidebar
          clusters={clusters}
          active={provider ? remoteAccess.to : active?.to}
          panels={panels}
          list={!isWide}
        />
      </nav>

      <div className={cx("min-w-0 flex-1 flex-col", atMenu ? "hidden md:flex" : "flex")}>
        <div className="flex h-14 shrink-0 items-center justify-between border-b border-line px-3 md:hidden">
          <LinkButton
            to={provider ? remoteAccess.to : "."}
            size="SM"
            theme="blank"
            LeadingIcon={BackIcon}
            text={provider ? remoteAccess.label : m.action_bar_settings()}
          />
          {close("SM")}
        </div>
        <div className="absolute top-2.5 right-2.5 hidden md:block">{close("XS")}</div>

        <div
          ref={contentRef}
          className="flex-1 overflow-y-auto [scrollbar-gutter:stable_both-edges]"
        >
          <div className="space-y-5 px-4 py-6 md:px-8 md:pt-11 md:pb-8">
            {isFailsafeMode && failsafeReason && <FailsafeModeBanner reason={failsafeReason} />}
            {provider && (
              <Link
                to={remoteAccess.to}
                className="hidden items-center gap-1.5 text-[13px] text-accent-ink hover:underline md:inline-flex"
              >
                <ArrowLeftIcon /> {remoteAccess.label}
              </Link>
            )}
            <SettingsPageIconContext.Provider
              value={active ? <SettingsDestinationTile destination={active} /> : null}
            >
              <SettingsPanelsContext.Provider value={announcePanels}>
                <div className="space-y-5" key={location.pathname}>
                  <Outlet context={{ vnc }} />
                </div>
              </SettingsPanelsContext.Provider>
            </SettingsPageIconContext.Provider>
          </div>
        </div>
      </div>
    </div>
  );
}
