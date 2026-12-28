import { CopyButton } from "@components/CopyButton";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";

import { Case } from "../../Case";

const report = `m00_b_tc35874x 4-000f: -----Signal status-----
m00_b_tc35874x 4-000f: TMDS signal detected: yes
m00_b_tc35874x 4-000f: Stable sync signal: yes
m00_b_tc35874x 4-000f: Configured format: 1920x1080p60.0 (2200x1125)`;

export default function CopyButtonLab() {
  return (
    <>
      <Case title="Alone">
        <CopyButton text="02:00:5e:10:20:30" />
      </Case>

      <Case title="Next to a value, and on a block of text" className="max-w-2xl">
        <SettingsSection>
          <SettingsItem
            title="MAC address"
            description="The hardware address of this JetKVM."
            action={
              <div className="flex items-center gap-x-1">
                <span className="font-mono text-[13px] text-ink select-all">02:00:5e:10:20:30</span>
                <CopyButton text="02:00:5e:10:20:30" />
              </div>
            }
          />
          <div className="relative">
            <CopyButton text={report} className="absolute top-2.5 right-3" />
            <pre className="pr-9 font-mono text-xs whitespace-pre-wrap text-ink-muted">
              {report}
            </pre>
          </div>
        </SettingsSection>
      </Case>
    </>
  );
}
