import { useCallback, useEffect, useState } from "react";
import { Navigate } from "react-router";
import { useDebounceValue } from "usehooks-ts";

import { AppleLogoIcon } from "@phosphor-icons/react/AppleLogo";
import { LinuxLogoIcon } from "@phosphor-icons/react/LinuxLogo";
import { WarningIcon } from "@phosphor-icons/react/Warning";
import { WindowsLogoIcon } from "@phosphor-icons/react/WindowsLogo";

import { Button } from "@components/Button";
import { CopyField } from "@components/CopyField";
import { FeatureCards } from "@components/FeatureTiles";
import { guestUpdateDescription, useGuestUpdateStart } from "@components/GuestUpdateStatusCard";
import { LinkCard, LinkCards } from "@components/LinkCard";
import { ClipboardArt, FileArt, InstallerArt, ShellArt, VideoArt } from "@components/LinkCardArt";
import OsServicesInstallerButton, {
  OsServicesOfflineInstaller,
} from "@components/OsServicesInstallerButton";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import { UsbDeviceFixes, UsbDeviceSet, useUsbDeviceSwitch } from "@components/UsbDeviceFixes";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import {
  useOsServicesInstaller,
  useOsServicesInstallerProgress,
} from "@hooks/useOsServicesInstaller";
import { OsServicesSettings, useCapability, useDeviceStore, useVideoStore } from "@hooks/stores";
import { clipboardShortcut } from "@hooks/useGuestClipboard";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

const formatResolution = (value: string) => value.replace("x", " × ");

const resolutionOptions = ["1280x720", "1920x1080", "2560x1440", "3840x2160"].map(value => ({
  value,
  label: formatResolution(value),
}));

// The live mode joins the dropdown as its own selected entry, labelled as
// current. It has a value of its own so the listed entry for the same mode
// stays selectable as the preference.
const currentResolutionValue = "current";
function resolutionOptionsWith(current: string | null) {
  if (current === null) return resolutionOptions;
  return [
    ...resolutionOptions,
    {
      value: currentResolutionValue,
      label: m.os_services_resolution_current({
        resolution: formatResolution(current),
      }),
    },
  ];
}

// Only a device with OS Services has OS Services settings; on any other the
// page sends its visitor to the general settings.
export default function SettingsOsServicesRoute() {
  const osServices = useCapability("os_services");
  const reported = useDeviceStore(state => state.capabilities !== null);
  if (osServices) return <OsServicesSettingsPage />;
  if (reported) return <Navigate to="../general" replace />;
  return (
    <SettingsPageHeader title={m.os_services_title()} description={m.os_services_description()} />
  );
}

function OsServicesSettingsPage() {
  const { send } = useJsonRpc();
  const [settings, setSettings] = useState<OsServicesSettings | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const displayModeOptions = [
    { value: "extend", label: m.os_services_display_mode_extend() },
    { value: "mirror", label: m.os_services_display_mode_mirror() },
  ];

  // An RPC reply and a settings announcement can cross. The announcement
  // carries the newer state (a change the reply would reflect is announced
  // too), so a reply is applied only if no announcement landed since the
  // request went out.
  const overtaken = useCallback((sequenceAtSend: number) => {
    return useVideoStore.getState().osServicesSettingsSequence !== sequenceAtSend;
  }, []);

  const load = useCallback(() => {
    setLoading(true);
    setLoadError(null);
    const sequenceAtSend = useVideoStore.getState().osServicesSettingsSequence;
    void send("getOsServicesSettings", {}, (response: JsonRpcResponse) => {
      setLoading(false);
      if ("error" in response) {
        const message = m.os_services_load_failed({
          error: response.error.data || m.unknown_error(),
        });
        setLoadError(message);
        notifications.error(message);
        return;
      }
      if (overtaken(sequenceAtSend)) return;
      setSettings(response.result as OsServicesSettings);
    });
  }, [send, overtaken]);

  useEffect(() => load(), [load]);

  // Games and OS-side changes can move the live mode away from the requested
  // resolution. The video element reports the geometry it decodes and
  // videoInputState events the source, so the dropdown shows what is
  // streaming; choosing a listed value requests it again.
  const { videoSource, hdmiState, width, height, osServicesSettings, osServices, guestUpdate } =
    useVideoStore();
  const startUpdate = useGuestUpdateStart();
  const installer = useOsServicesInstaller();
  const installerProgress = useOsServicesInstallerProgress();
  // The sender exits to install the update, so until it is back the KVM
  // reports no sender and no package it can install. The phase still says
  // that the update runs.
  const runningUpdate =
    guestUpdate?.phase === "downloading" ||
    guestUpdate?.phase === "sending" ||
    guestUpdate?.phase === "installing"
      ? guestUpdate
      : null;
  // A sender had an approved session with this KVM, now or earlier. Before
  // that the page shows the setup; after it, the feature settings, and a
  // sender that is away is not a missing installation.
  const seenBefore = !!osServices.sender || !!settings?.last_sender_version;
  const firstInstall =
    !!settings?.enabled &&
    !runningUpdate &&
    !osServices.connected &&
    !osServices.approvalPending &&
    !seenBefore;
  // A connected sender that has not registered video cannot act on the
  // video setting: it has no capture yet (no Screen Recording grant, no
  // display), or the KVM has faulted video or blocked repeated handovers.
  const videoUnavailable =
    osServices.connected && (!osServices.videoRegistered || !!osServices.videoError);
  const liveResolution =
    videoSource === "guest" && hdmiState === "ready" && width > 0 && height > 0
      ? `${width}x${height}`
      : null;
  const mismatched =
    settings !== null &&
    settings.video_enabled &&
    liveResolution !== null &&
    liveResolution !== settings.resolution;
  // A freshly requested mode takes a second or two to reach the stream (a
  // Linux guest also restarts capture on the modeset), so a mismatch only
  // counts as drift once it has outlived that. The key names one mismatch:
  // a new live mode, a new request, or a repeat of the same request starts
  // a new wait, and an expired key from an earlier mismatch never matches.
  const [resolutionRequests, setResolutionRequests] = useState(0);
  const driftKey = mismatched
    ? `${liveResolution}/${settings.resolution}/${resolutionRequests}`
    : null;
  const [expiredDriftKey] = useDebounceValue(driftKey, 5000);
  const currentResolution =
    driftKey !== null && expiredDriftKey === driftKey ? liveResolution : null;

  // Follow settings changed by another connected client.
  useEffect(() => {
    if (osServicesSettings) setSettings(osServicesSettings);
  }, [osServicesSettings]);

  const update = useCallback(
    (next: OsServicesSettings) => {
      if (!settings) return;
      const previous = settings;
      setSettings(next);
      setLoading(true);
      const sequenceAtSend = useVideoStore.getState().osServicesSettingsSequence;
      void send("setOsServicesSettings", { settings: next }, (response: JsonRpcResponse) => {
        setLoading(false);
        if ("error" in response) {
          if (!overtaken(sequenceAtSend)) setSettings(previous);
          notifications.error(
            m.os_services_save_failed({
              error: response.error.data || m.unknown_error(),
            }),
          );
          return;
        }
        if (!overtaken(sequenceAtSend)) setSettings(response.result as OsServicesSettings);
        notifications.success(m.os_services_saved());
      });
    },
    [send, settings, overtaken],
  );

  const [requestedEnabled, setRequestedEnabled] = useState(false);
  const onUsbApplied = useCallback((set: UsbDeviceSet) => {
    setSettings(current => current && { ...current, enabled: set.os_services ?? current.enabled });
    notifications.success(m.os_services_saved());
  }, []);
  const usb = useUsbDeviceSwitch(onUsbApplied);
  const switching = usb.busy || !!usb.choice;

  return (
    <>
      <SettingsPageHeader title={m.os_services_title()} description={m.os_services_description()} />

      <div className="flex items-center gap-3 rounded-xl bg-amber-500/10 px-4 py-3">
        <WarningIcon weight="fill" className="size-5 shrink-0 text-amber-600 dark:text-amber-400" />
        <p className="text-sm font-medium text-amber-800 dark:text-amber-200">
          {m.os_services_experimental()}
        </p>
      </div>

      {!settings ? (
        <SettingsSection>
          <SettingsItem
            title={m.os_services_title()}
            description={loadError ?? m.os_services_description()}
            loading={loading}
            action={
              !loading ? (
                <Button
                  size="SM"
                  theme="light"
                  text={m.retry()}
                  onClick={load}
                  data-testid="os-services-settings-retry"
                />
              ) : undefined
            }
          />
        </SettingsSection>
      ) : (
        <>
          <SettingsSection>
            <SettingsItem
              title={m.os_services_enable_title()}
              description={m.os_services_enable_description()}
              loading={loading || usb.busy}
            >
              <Switch
                checked={switching ? requestedEnabled : settings.enabled}
                disabled={loading || switching}
                data-testid="os-services-enabled"
                onChange={event => {
                  const enabled = event.target.checked;
                  setRequestedEnabled(enabled);
                  usb.request({ os_services: enabled }, () => update({ ...settings, enabled }));
                }}
              />
            </SettingsItem>
            <UsbDeviceFixes usb={usb} />

            {settings.enabled && (
              <>
                {runningUpdate ? (
                  <SettingsItem
                    title={m.guest_update_settings_title()}
                    description={guestUpdateDescription(runningUpdate)}
                    action={
                      <Button
                        size="SM"
                        theme="primary"
                        text={m.guest_update_install()}
                        loading
                        disabled
                        data-testid="os-services-update-install"
                      />
                    }
                  />
                ) : (
                  osServices.sender && (
                    <SettingsItem
                      title={m.guest_update_settings_title()}
                      description={
                        guestUpdate?.available && !guestUpdate.installable && installerProgress
                          ? installerProgress
                          : !guestUpdate?.available
                            ? m.guest_update_settings_current({
                                current: osServices.sender.version,
                              })
                            : guestUpdate.automatic && guestUpdate.installable
                              ? m.guest_update_settings_automatic({
                                  current: osServices.sender.version,
                                  version: guestUpdate.version,
                                })
                              : m.guest_update_settings_available({
                                  current: osServices.sender.version,
                                  version: guestUpdate.version,
                                })
                      }
                      action={
                        guestUpdate?.available ? (
                          guestUpdate.installable ? (
                            <Button
                              size="SM"
                              theme="primary"
                              text={m.guest_update_install()}
                              onClick={startUpdate}
                              data-testid="os-services-update-install"
                            />
                          ) : (
                            <OsServicesInstallerButton
                              installer={installer}
                              version={guestUpdate.version}
                              theme="light"
                              testId="os-services-update-mount-installer"
                              menuTestId="os-services-update-installer-menu"
                            />
                          )
                        ) : undefined
                      }
                    />
                  )
                )}

                {!runningUpdate &&
                  !osServices.connected &&
                  !osServices.approvalPending &&
                  seenBefore && (
                    <SettingsItem
                      title={m.os_services_away_title()}
                      description={
                        installerProgress ??
                        m.os_services_away_description({
                          version: settings.last_sender_version ?? "",
                        })
                      }
                      action={
                        <OsServicesInstallerButton
                          installer={installer}
                          theme="light"
                          testId="os-services-mount-installer"
                          menuTestId="os-services-installer-menu"
                        />
                      }
                    />
                  )}

                {osServices.fingerprint && (
                  <SettingsItem
                    title={m.os_services_fingerprint_title()}
                    description={
                      osServices.approvalPending ? (
                        <span className="text-amber-700 dark:text-amber-500">
                          {m.os_services_fingerprint_pending()}
                        </span>
                      ) : (
                        m.os_services_fingerprint_description()
                      )
                    }
                    action={
                      <CopyField
                        value={osServices.fingerprint}
                        testId="os-services-fingerprint-copy"
                      />
                    }
                  />
                )}
              </>
            )}
          </SettingsSection>

          {!settings.enabled && (
            <>
              <FeatureCards
                features={[
                  {
                    title: m.os_services_feature_video_title(),
                    description: m.os_services_feature_video_description(),
                    art: <VideoArt />,
                  },
                  {
                    title: m.os_services_feature_clipboard_title(),
                    description: m.os_services_feature_clipboard_description(),
                    art: <ClipboardArt />,
                  },
                  {
                    title: m.os_services_feature_files_title(),
                    description: m.os_services_feature_files_description(),
                    art: <FileArt />,
                  },
                  {
                    title: m.os_services_feature_terminal_title(),
                    description: m.os_services_feature_terminal_description(),
                    art: <ShellArt />,
                  },
                ]}
              />
              <p className="flex flex-wrap items-center gap-x-1.5 px-4 text-xs leading-5 text-ink-subtle">
                <WindowsLogoIcon weight="fill" aria-hidden className="size-3.5" />
                <AppleLogoIcon weight="fill" aria-hidden className="size-3.5" />
                <LinuxLogoIcon weight="fill" aria-hidden className="size-3.5" />
                <span className="ml-0.5">{m.os_services_platforms()}</span>
                <a
                  href="https://jetkvm.com/os-services"
                  target="_blank"
                  rel="noopener noreferrer"
                  className="font-medium text-accent-ink hover:underline"
                >
                  {m.learn_more()}
                </a>
              </p>
            </>
          )}

          {firstInstall && (
            <LinkCards>
              <LinkCard
                onClick={() => void installer.mount()}
                loading={installer.mounting}
                title={m.os_services_install_title()}
                description={installerProgress ?? m.os_services_setup_description()}
                art={<InstallerArt />}
                secondary={<OsServicesOfflineInstaller installer={installer} />}
                testId="os-services-mount-installer"
              />
            </LinkCards>
          )}

          {settings.enabled && seenBefore && (
            <>
              <SettingsSection title={m.os_services_video_section_title()}>
                <SettingsItem
                  title={m.os_services_video_title()}
                  description={
                    videoUnavailable ? (
                      <>
                        {m.os_services_video_description()}
                        <span className="mt-0.5 block text-amber-700 dark:text-amber-500">
                          {osServices.videoError
                            ? m.os_services_video_faulted({
                                error: osServices.videoError,
                              })
                            : m.os_services_video_unregistered()}
                        </span>
                      </>
                    ) : (
                      m.os_services_video_description()
                    )
                  }
                  loading={loading}
                >
                  <Switch
                    checked={settings.video_enabled}
                    disabled={loading || switching}
                    onChange={event => update({ ...settings, video_enabled: event.target.checked })}
                  />
                </SettingsItem>

                <SettingsItem
                  title={m.os_services_capture_title()}
                  description={m.os_services_capture_description()}
                >
                  <Select
                    size="SM"
                    className="min-w-52"
                    value={settings.capture_display}
                    disabled={loading || switching}
                    options={[
                      { value: "", label: m.os_services_capture_auto() },
                      ...Array.from(
                        new Set([...(osServices.sender?.displays ?? []), settings.capture_display]),
                      )
                        .filter(Boolean)
                        .map(name => ({ value: name, label: name })),
                    ]}
                    onChange={next => update({ ...settings, capture_display: next })}
                  />
                </SettingsItem>
                <SettingsItem
                  title={m.os_services_resolution_title()}
                  description={m.os_services_resolution_description()}
                >
                  <Select
                    size="SM"
                    className="min-w-52"
                    value={
                      currentResolution === null ? settings.resolution : currentResolutionValue
                    }
                    options={resolutionOptionsWith(currentResolution)}
                    disabled={loading || switching}
                    onChange={next => {
                      if (next === currentResolutionValue) return;
                      setResolutionRequests(count => count + 1);
                      update({ ...settings, resolution: next });
                    }}
                  />
                </SettingsItem>

                <SettingsItem
                  title={m.os_services_display_mode_title()}
                  description={m.os_services_display_mode_description()}
                >
                  <Select
                    size="SM"
                    className="min-w-52"
                    value={settings.display_mode}
                    options={displayModeOptions}
                    disabled={loading || switching}
                    onChange={next =>
                      update({
                        ...settings,
                        display_mode: next as OsServicesSettings["display_mode"],
                      })
                    }
                  />
                </SettingsItem>
              </SettingsSection>

              <SettingsSection title={m.os_services_access_title()}>
                {(
                  [
                    [
                      "terminal_enabled",
                      m.os_services_terminal_title(),
                      m.os_services_terminal_description(),
                    ],
                    [
                      "files_enabled",
                      m.os_services_files_title(),
                      m.os_services_files_description(),
                    ],
                    [
                      "clipboard_enabled",
                      m.os_services_clipboard_title(),
                      m.os_services_clipboard_description({
                        paste: clipboardShortcut("V"),
                        copy: clipboardShortcut("C"),
                      }),
                    ],
                    [
                      "accessibility_enabled",
                      m.os_services_accessibility_title(),
                      m.os_services_accessibility_description(),
                    ],
                  ] as const
                ).map(([field, title, description]) => (
                  <SettingsItem
                    key={field}
                    title={title}
                    description={description}
                    loading={loading}
                  >
                    <Switch
                      checked={settings[field]}
                      disabled={loading || switching}
                      onChange={event => update({ ...settings, [field]: event.target.checked })}
                    />
                  </SettingsItem>
                ))}
              </SettingsSection>
            </>
          )}
        </>
      )}
    </>
  );
}
