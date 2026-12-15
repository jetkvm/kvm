import { WifiSlashIcon } from "@phosphor-icons/react/WifiSlash";

import { Button } from "@components/Button";
import { SplitButtonCaret, SplitButtonGroup, SplitButtonPrimary } from "@components/SplitButton";
import { useCapability } from "@hooks/stores";
import { useOsServicesInstaller, useOsServicesInstallerCard } from "@hooks/useOsServicesInstaller";
import { m } from "@localizations/messages.js";

// "Mount installer" mounts the installer disc in the KVM's firmware at once.
// On a device with removable storage its menu saves the offline installer
// of `version`, or of the newest stable release, to the TF card first, for a
// target computer without internet; any other device has no menu.
export default function OsServicesInstallerButton({
  installer,
  version,
  theme,
  testId,
  menuTestId,
}: {
  installer: ReturnType<typeof useOsServicesInstaller>;
  version?: string;
  theme: "light" | "primary";
  testId: string;
  menuTestId: string;
}) {
  const removableStorage = useCapability("removable_storage");
  const cardReady = useOsServicesInstallerCard();
  if (!removableStorage) {
    return (
      <Button
        size="SM"
        theme={theme}
        text={m.os_services_install_button()}
        loading={installer.mounting}
        onClick={() => void installer.mount()}
        data-testid={testId}
      />
    );
  }
  return (
    <SplitButtonGroup>
      <SplitButtonPrimary
        theme={theme}
        size="SM"
        label={m.os_services_install_button()}
        loading={installer.mounting}
        onClick={() => void installer.mount()}
        data-testid={testId}
      />
      <SplitButtonCaret
        theme={theme}
        size="SM"
        disabled={installer.mounting}
        data-testid={menuTestId}
        menuItems={[
          {
            label: m.os_services_install_offline(),
            description: cardReady === false ? m.os_services_install_no_card() : undefined,
            disabled: cardReady === false,
            onClick: () => void installer.mountOffline(version),
          },
        ]}
      />
    </SplitButtonGroup>
  );
}

export function OsServicesOfflineInstaller({
  installer,
}: {
  installer: ReturnType<typeof useOsServicesInstaller>;
}) {
  const removableStorage = useCapability("removable_storage");
  if (!removableStorage) return null;
  return (
    <Button
      size="XS"
      theme="blank"
      text={m.os_services_install_offline()}
      LeadingIcon={WifiSlashIcon}
      disabled={installer.mounting}
      onClick={() => void installer.mountOffline()}
      data-testid="os-services-mount-offline-installer"
    />
  );
}
