import { MonitorIcon as VideoOpenIcon } from "@solar-icons/react/bold-duotone/monitor";
import { MonitorIcon as VideoIcon } from "@solar-icons/react/linear/monitor";

import { Button } from "@components/Button";
import { Checkbox } from "@components/Checkbox";
import { InputFieldWithLabel } from "@components/InputField";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader, SettingsPageIconContext } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { SettingsDestinationTile } from "@components/SettingsSidebar";
import Switch from "@components/Switch";

import { Case } from "../../Case";

const options = [
  { value: "high", label: "High" },
  { value: "low", label: "Low" },
];

const wide = [{ value: "all", label: "Keyboard, mouse, mass storage and audio" }];

export default function SettingsRowsLab() {
  return (
    <>
      <Case title="Page header" className="max-w-2xl space-y-6">
        <SettingsPageIconContext.Provider
          value={
            <SettingsDestinationTile
              destination={{
                to: "video",
                label: "Video",
                icon: VideoIcon,
                openIcon: VideoOpenIcon,
              }}
            />
          }
        >
          <SettingsPageHeader title="Video" description="The picture you see." />
        </SettingsPageIconContext.Provider>
        <SettingsPageHeader
          title="Macros"
          description="A macro sends a key sequence with one click."
          action={<Button size="SM" theme="primary" text="New macro" />}
        />
      </Case>

      <Case title="Section with rows" className="max-w-2xl space-y-6">
        <SettingsSection>
          <SettingsItem title="Screen brightness">
            <Select size="SM" value="high" options={options} onChange={() => undefined} />
          </SettingsItem>
          <SettingsItem
            title="HDMI sleep"
            description="Stops video capture after 90 idle seconds."
            badge="Experimental"
          >
            <Switch defaultChecked />
          </SettingsItem>
          <SettingsItem title="Loading" description="The value is not known yet." loading>
            <Switch disabled />
          </SettingsItem>
          <SettingsItem
            title="Reboot JetKVM"
            description="The target computer stays on."
            action={<Button size="SM" theme="light" text="Reboot" />}
          />
        </SettingsSection>
      </Case>

      <Case title="Section with title, action and footer" className="max-w-2xl space-y-6">
        <SettingsSection
          title="Power saving"
          description="Use less power when nobody is connected."
          action={{ text: "Reset" }}
          footer="The screen wakes when you touch it or when the connection changes."
        >
          <SettingsItem title="Dim after">
            <Select size="SM" value="high" options={options} onChange={() => undefined} />
          </SettingsItem>
          <SettingsItem title="Turn off after">
            <Select size="SM" value="low" options={options} onChange={() => undefined} />
          </SettingsItem>
        </SettingsSection>
      </Case>

      <Case title="Wide control wraps below the text" className="max-w-sm space-y-6">
        <SettingsSection>
          <SettingsItem title="Devices" description="What the target computer sees.">
            <Select size="SM" value="all" options={wide} onChange={() => undefined} />
          </SettingsItem>
        </SettingsSection>
      </Case>

      <Case title="Form saved with a button" className="max-w-2xl space-y-6">
        <SettingsSection>
          <SettingsItem title="Keyboard">
            <Checkbox defaultChecked />
          </SettingsItem>
          <SettingsItem title="Mass storage" description="Needed for virtual media.">
            <Checkbox />
          </SettingsItem>
          <div>
            <InputFieldWithLabel label="Hostname" placeholder="jetkvm" />
          </div>
          <div className="flex gap-x-2">
            <Button size="SM" theme="primary" text="Apply" />
            <Button size="SM" theme="light" text="Restore default" />
          </div>
        </SettingsSection>
      </Case>

      <Case title="Badges" className="max-w-2xl space-y-6">
        <SettingsSection>
          {(["info", "success", "warning", "danger"] as const).map(theme => (
            <SettingsItem key={theme} title={`Badge: ${theme}`} badge="Beta" badgeTheme={theme}>
              <Switch />
            </SettingsItem>
          ))}
        </SettingsSection>
      </Case>
    </>
  );
}
