import { WarningIcon } from "@phosphor-icons/react/Warning";
import { useState } from "react";

import { DOWNGRADE_VERSION } from "@/ui.config";
import { Button, LinkButton } from "@components/Button";
import { GitHubIcon } from "@components/Icons";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import { ScreenHeading, VideoScreen } from "@components/VideoScreen";
import { useDeviceStore } from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";

import { sleep } from "../utils";

const REPORT_DELAY_MS = 2000;

const reasons: Record<string, string> = {
  native: "The native process failed several times, so this JetKVM turned it off.",
};

const otherReason =
  "A critical process failed. You can still reach this JetKVM, but some functions may not work.";

function issueUrl(reason: string, appVersion: string | null, systemVersion: string | null) {
  const body = `## Issue Description
The \`${reason}\` stack encountered repeated failures and failsafe mode was activated.

**Reason:** \`${reason}\`
**Timestamp:** ${new Date().toISOString()}
**App Version:** ${appVersion || "Unknown"}
**System Version:** ${systemVersion || "Unknown"}

## Logs
Please attach the diagnostics ZIP file that was downloaded to your computer.

> [!NOTE]
> Please remove any sensitive information from the logs before attaching. The reports are public and can be viewed by anyone.

## Additional Context
[Please describe what you were doing when this occurred]`;

  return (
    `https://github.com/jetkvm/kvm/issues/new?` +
    `title=${encodeURIComponent(`Recovery Mode: ${reason} process issue`)}&` +
    `body=${encodeURIComponent(body)}`
  );
}

export function FailSafeModeOverlay({ reason }: { reason: string }) {
  const { navigateTo } = useDeviceUiNavigation();
  const { appVersion, systemVersion } = useDeviceStore();
  const [reporting, setReporting] = useState(false);

  const openIssue = async () => {
    setReporting(true);
    await sleep(REPORT_DELAY_MS);
    window.open(issueUrl(reason, appVersion, systemVersion), "_blank");
    setReporting(false);
  };

  return (
    <div className="isolate h-full w-full animate-appear">
      <VideoScreen>
        <div className="w-full max-w-lg space-y-5">
          <ScreenHeading
            Icon={WarningIcon}
            title="Fail safe mode"
            description={reasons[reason] ?? otherReason}
          />
          <SettingsSection>
            <SettingsItem
              title="Report the problem"
              description="Downloads the logs and opens an issue on GitHub. Attach the logs to the issue."
              action={
                <span onClick={() => void openIssue()}>
                  <LinkButton
                    to="/diagnostics"
                    reloadDocument
                    download
                    theme="primary"
                    size="SM"
                    LeadingIcon={GitHubIcon}
                    loading={reporting}
                    disabled={reporting}
                    text="Report"
                  />
                </span>
              }
            />
            <SettingsItem
              title="Reboot this JetKVM"
              action={
                <Button
                  size="SM"
                  theme="light"
                  text="Reboot"
                  onClick={() => navigateTo("/settings/general/reboot")}
                />
              }
            />
            <SettingsItem
              title={`Go back to version ${DOWNGRADE_VERSION}`}
              action={
                <Button
                  size="SM"
                  theme="light"
                  text="Downgrade"
                  onClick={() =>
                    navigateTo(`/settings/general/update?custom_app_version=${DOWNGRADE_VERSION}`)
                  }
                />
              }
            />
          </SettingsSection>
        </div>
      </VideoScreen>
    </div>
  );
}
