import { Fragment, useCallback, useEffect, useRef } from "react";
import { MdOutlineContentPasteGo } from "react-icons/md";
import {
  LuCable,
  LuExternalLink,
  LuHardDrive,
  LuMaximize,
  LuScanText,
  LuSettings,
  LuSignal,
  LuTerminal,
  LuX,
} from "react-icons/lu";
import { FaKeyboard } from "react-icons/fa6";
import { Popover, PopoverButton, PopoverPanel } from "@headlessui/react";
import { CommandLineIcon } from "@heroicons/react/20/solid";

import { SplitButtonGroup, SplitButtonPrimary, SplitButtonCaret } from "@components/SplitButton";

import { cx } from "@/cva.config";
import {
  AvailableTerminalTypes,
  useHidStore,
  useMountMediaStore,
  useCapability,
  useSettingsStore,
  useUiStore,
  useVideoStore,
} from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { phoneKeyboardInputId } from "@components/VirtualKeyboardPhone";
import ScrollFade from "@components/ScrollFade";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { Button } from "@components/Button";
import Container from "@components/Container";
import PasteModal from "@components/popovers/PasteModal";
import WakeOnLanModal from "@components/popovers/WakeOnLan/Index";
import MountPopopover from "@components/popovers/MountPopover";
import ExtensionPopover from "@components/popovers/ExtensionPopover";
import HostMediaPopover, { HostMediaIcon } from "@components/popovers/HostMediaPopover";
import { useHostMediaStore } from "@hooks/useHostMedia";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";

export default function Actionbar({
  requestFullscreen,
}: {
  requestFullscreen: () => Promise<void>;
}) {
  const { navigateTo } = useDeviceUiNavigation();
  const { isVirtualKeyboardEnabled, setVirtualKeyboardEnabled } = useHidStore();
  const isPhone = usePhoneLayout();
  const toggleVirtualKeyboard = () => {
    const phoneInput = document.getElementById(phoneKeyboardInputId);
    if (isPhone && phoneInput && !isVirtualKeyboardEnabled) return phoneInput.focus();
    setVirtualKeyboardEnabled(!isVirtualKeyboardEnabled);
  };
  const {
    setDisableVideoFocusTrap,
    terminalType,
    setTerminalType,
    toggleSidebarView,
    isOcrMode,
    setOcrMode,
    pendingPasteText,
    usbSerialConsoleEnabled,
    setUsbSerialConsoleEnabled,
    isEmbedMode,
  } = useUiStore();
  const pasteButtonRef = useRef<HTMLButtonElement>(null);
  const barScroll = useRef<HTMLDivElement>(null);

  // A clipboard chord on the video hands its text to the paste popover; the
  // popover consumes the text once it is open.
  useEffect(() => {
    if (pendingPasteText === null) return;
    const button = pasteButtonRef.current;
    if (button && !button.hasAttribute("data-open")) button.click();
  }, [pendingPasteText]);
  const { remoteVirtualMediaState } = useMountMediaStore();
  const { width: videoWidth, height: videoHeight } = useVideoStore();
  const { developerMode } = useSettingsStore();
  const shell = useCapability("shell");
  const kvmTerminal = developerMode && shell;
  const extensions = useCapability("extensions");
  const usbSerial = useCapability("usb_serial");
  const usbSerialConsole = usbSerialConsoleEnabled && usbSerial;
  // An OS Services sender on a device with OS Services can offer a shell.
  const osServices = useCapability("os_services");
  const guestTerminal = useVideoStore(state => state.guestTerminal) && osServices;
  const { send } = useJsonRpc();
  const hostMediaSharing = useHostMediaStore(s => !!s.camera || !!s.microphone);
  const speakerSound = useHostMediaStore(s => s.speakerSound);

  useEffect(() => {
    send("getUsbDevices", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      const devices = resp.result as { serial_console?: boolean };
      setUsbSerialConsoleEnabled(devices.serial_console === true);
    });
  }, [send, setUsbSerialConsoleEnabled]);

  // This is the only way to get a reliable state change for the popover
  // at time of writing this there is no mount, or unmount event for the popover
  const isOpen = useRef<boolean>(false);
  const checkIfStateChanged = useCallback(
    (open: boolean) => {
      if (open !== isOpen.current) {
        isOpen.current = open;
        if (!open) {
          setTimeout(() => {
            setDisableVideoFocusTrap(false);
            console.debug("Popover is closing. Returning focus trap to video");
          }, 0);
        }
      }
    },
    [setDisableVideoFocusTrap],
  );

  // The terminals this session can open, first one on the button, the rest
  // in its menu.
  const terminals: {
    type: AvailableTerminalTypes;
    label: string;
    icon: React.FC<{ className: string | undefined }>;
  }[] = [
    ...(kvmTerminal
      ? [{ type: "kvm" as const, label: m.kvm_terminal(), icon: CommandLineIcon }]
      : []),
    ...(usbSerialConsole
      ? [{ type: "cdcacm" as const, label: "USB Serial Console", icon: LuTerminal }]
      : []),
    ...(guestTerminal
      ? [{ type: "guest" as const, label: m.guest_terminal(), icon: LuTerminal }]
      : []),
  ];
  const toggleTerminal = (type: AvailableTerminalTypes) =>
    setTerminalType(terminalType === type ? "none" : type);

  return (
    <Container
      className={cx(
        "border-b border-b-slate-800/20 bg-white dark:border-b-slate-300/20 dark:bg-slate-900",
        { "relative px-2": isPhone },
      )}
    >
      {isPhone && <ScrollFade target={barScroll} className="from-white dark:from-slate-900" />}
      <div
        ref={barScroll}
        onKeyUp={e => e.stopPropagation()}
        onKeyDown={e => e.stopPropagation()}
        className={cx(
          "flex items-center justify-between gap-x-4 gap-y-2 py-1.5",
          isPhone ? "overflow-x-auto [scrollbar-width:none]" : "flex-wrap",
        )}
      >
        <div
          className={cx(
            "relative flex items-center gap-x-2 gap-y-2",
            isPhone ? "shrink-0" : "flex-wrap",
          )}
        >
          {terminals.length > 1 ? (
            <SplitButtonGroup>
              <SplitButtonPrimary
                icon={terminals[0].icon}
                label={terminals[0].label}
                onClick={() => toggleTerminal(terminals[0].type)}
              />
              <SplitButtonCaret
                menuItems={terminals.slice(1).map(terminal => ({
                  label: terminal.label,
                  icon: terminal.icon,
                  onClick: () => toggleTerminal(terminal.type),
                  active: terminalType === terminal.type,
                }))}
              />
            </SplitButtonGroup>
          ) : terminals.length === 1 ? (
            <Button
              size="XS"
              theme="light"
              text={terminals[0].label}
              LeadingIcon={terminals[0].icon}
              onClick={() => toggleTerminal(terminals[0].type)}
            />
          ) : null}
          <Popover>
            <SplitButtonGroup>
              <PopoverButton
                as={SplitButtonPrimary}
                ref={pasteButtonRef}
                icon={MdOutlineContentPasteGo}
                label={m.paste_text()}
                onClick={() => setDisableVideoFocusTrap(true)}
              />
              <SplitButtonCaret
                menuItems={[
                  {
                    label: m.action_bar_copy_text(),
                    icon: LuScanText,
                    onClick: () => setOcrMode(!isOcrMode),
                    active: isOcrMode,
                    disabled: videoWidth === 0 || videoHeight === 0,
                  },
                ]}
              />
            </SplitButtonGroup>
            <PopoverPanel
              anchor="bottom start"
              transition
              className={cx(
                "z-10 flex w-[420px] origin-top flex-col overflow-visible!",
                "flex origin-top flex-col transition duration-300 ease-out data-closed:translate-y-8 data-closed:opacity-0",
              )}
            >
              {({ open }) => {
                checkIfStateChanged(open);
                return (
                  <div className="mx-auto w-full max-w-xl">
                    <PasteModal />
                  </div>
                );
              }}
            </PopoverPanel>
          </Popover>
          <div className="relative">
            <Popover>
              <PopoverButton as={Fragment}>
                <Button
                  size="XS"
                  theme="light"
                  text={m.action_bar_virtual_media()}
                  LeadingIcon={({ className }) => {
                    return (
                      <>
                        <LuHardDrive className={className} />
                        <div
                          className={cx(className, "h-2 w-2 rounded-full bg-blue-700", {
                            hidden: !remoteVirtualMediaState,
                          })}
                        />
                      </>
                    );
                  }}
                  onClick={() => {
                    setDisableVideoFocusTrap(true);
                  }}
                />
              </PopoverButton>
              <PopoverPanel
                anchor="bottom start"
                transition
                className={cx(
                  "z-10 flex w-[420px] origin-top flex-col overflow-visible!",
                  "flex origin-top flex-col transition duration-300 ease-out data-closed:translate-y-8 data-closed:opacity-0",
                )}
              >
                {({ open }) => {
                  checkIfStateChanged(open);
                  return (
                    <div className="mx-auto w-full max-w-xl">
                      <MountPopopover />
                    </div>
                  );
                }}
              </PopoverPanel>
            </Popover>
          </div>
          <div>
            <Popover>
              <PopoverButton as={Fragment}>
                <Button
                  size="XS"
                  theme="light"
                  text={m.action_bar_wake_on_lan()}
                  onClick={() => {
                    setDisableVideoFocusTrap(true);
                  }}
                  LeadingIcon={({ className }) => (
                    <svg
                      className={className}
                      xmlns="http://www.w3.org/2000/svg"
                      viewBox="0 0 24 24"
                      fill="none"
                      stroke="currentColor"
                      strokeWidth="2"
                      strokeLinecap="round"
                      strokeLinejoin="round"
                    >
                      <path d="m15 20 3-3h2a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h2l3 3z" />
                      <path d="M6 8v1" />
                      <path d="M10 8v1" />
                      <path d="M14 8v1" />
                      <path d="M18 8v1" />
                    </svg>
                  )}
                />
              </PopoverButton>
              <PopoverPanel
                anchor="bottom start"
                transition
                style={{
                  transitionProperty: "opacity",
                }}
                className={cx(
                  "z-10 flex w-[420px] origin-top flex-col overflow-visible!",
                  "flex origin-top flex-col transition duration-300 ease-out data-closed:translate-y-8 data-closed:opacity-0",
                )}
              >
                {({ open }) => {
                  checkIfStateChanged(open);
                  return (
                    <div className="mx-auto w-full max-w-xl">
                      <WakeOnLanModal />
                    </div>
                  );
                }}
              </PopoverPanel>
            </Popover>
          </div>
          <Popover>
            <PopoverButton as={Fragment}>
              <Button
                size="XS"
                theme="light"
                text={m.action_bar_host_media()}
                data-testid="action-bar-host-media"
                LeadingIcon={({ className }) => (
                  <HostMediaIcon
                    className={className}
                    sound={speakerSound}
                    sharing={hostMediaSharing}
                  />
                )}
                onClick={() => setDisableVideoFocusTrap(true)}
              />
            </PopoverButton>
            <PopoverPanel
              anchor="bottom start"
              transition
              className={cx(
                "z-10 flex w-[420px] origin-top flex-col overflow-visible!",
                "flex origin-top flex-col transition duration-300 ease-out data-closed:translate-y-8 data-closed:opacity-0",
              )}
            >
              {({ open }) => {
                checkIfStateChanged(open);
                return <HostMediaPopover />;
              }}
            </PopoverPanel>
          </Popover>
          <div className="hidden lg:block">
            <Button
              size="XS"
              theme="light"
              text={m.action_bar_virtual_keyboard()}
              LeadingIcon={FaKeyboard}
              onClick={toggleVirtualKeyboard}
            />
          </div>
        </div>

        <div
          className={cx("flex items-center gap-x-2 gap-y-2", isPhone ? "shrink-0" : "flex-wrap")}
        >
          {extensions && (
            <Popover>
              <PopoverButton as={Fragment}>
                <Button
                  size="XS"
                  theme="light"
                  text={m.action_bar_extension()}
                  LeadingIcon={LuCable}
                  onClick={() => {
                    setDisableVideoFocusTrap(true);
                  }}
                />
              </PopoverButton>
              <PopoverPanel
                anchor="bottom start"
                transition
                className={cx(
                  "z-10 flex w-[420px] flex-col overflow-visible!",
                  "flex origin-top flex-col transition duration-300 ease-out data-closed:translate-y-8 data-closed:opacity-0",
                )}
              >
                {({ open }) => {
                  checkIfStateChanged(open);
                  return <ExtensionPopover />;
                }}
              </PopoverPanel>
            </Popover>
          )}

          <div className="block lg:hidden">
            <Button
              size="XS"
              theme="light"
              text={m.action_bar_virtual_keyboard()}
              LeadingIcon={FaKeyboard}
              onClick={toggleVirtualKeyboard}
            />
          </div>
          <div className="hidden md:block">
            <Button
              size="XS"
              theme="light"
              text={m.action_bar_connection_stats()}
              LeadingIcon={({ className }) => (
                <LuSignal className={cx(className, "mb-0.5 text-green-500")} strokeWidth={4} />
              )}
              onClick={() => {
                toggleSidebarView("connection-stats");
              }}
            />
          </div>
          {!isEmbedMode && (
            <div>
              <Button
                size="XS"
                theme="light"
                text={m.action_bar_settings()}
                LeadingIcon={LuSettings}
                onClick={() => {
                  setDisableVideoFocusTrap(true);
                  navigateTo("/settings");
                }}
              />
            </div>
          )}

          <div className="hidden items-center gap-x-2 lg:flex">
            <div className="h-4 w-px bg-slate-300 dark:bg-slate-600" />
            {isEmbedMode ? (
              <Button
                size="XS"
                theme="light"
                text={m.close()}
                LeadingIcon={LuX}
                onClick={() => window.close()}
              />
            ) : (
              <SplitButtonGroup>
                <SplitButtonPrimary
                  icon={LuMaximize}
                  label={m.action_bar_fullscreen()}
                  onClick={() => requestFullscreen()}
                />
                <SplitButtonCaret
                  menuItems={[
                    {
                      label: m.action_bar_compact_window(),
                      icon: LuExternalLink,
                      onClick: () => {
                        const url = new URL(window.location.href);
                        url.searchParams.set("embed", "");
                        window.open(url.toString(), "_blank", "noopener");
                      },
                    },
                  ]}
                />
              </SplitButtonGroup>
            )}
          </div>
        </div>
      </div>
    </Container>
  );
}
