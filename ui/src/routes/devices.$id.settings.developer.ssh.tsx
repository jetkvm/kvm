import { useEffect, useState } from "react";

import { Button, LinkButton } from "@components/Button";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { TextAreaWithLabel } from "@components/TextArea";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

export default function SettingsDeveloperSshRoute() {
  const { send } = useJsonRpc();
  const [sshKey, setSSHKey] = useState("");

  useEffect(() => {
    send("getSSHKeyState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      setSSHKey(resp.result as string);
    });
  }, [send]);

  const save = () => {
    send("setSSHKeyState", { sshKey }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.advanced_error_update_ssh_key({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      notifications.success(m.advanced_success_update_ssh_key());
    });
  };

  return (
    <>
      <SettingsPageHeader
        title={m.advanced_ssh_access_title()}
        description={m.advanced_ssh_access_description()}
      />
      <SettingsSection>
        <div className="space-y-3">
          <TextAreaWithLabel
            label={m.advanced_ssh_public_key_label()}
            value={sshKey || ""}
            rows={4}
            onChange={e => setSSHKey(e.target.value)}
            placeholder={m.advanced_ssh_public_key_placeholder()}
          />
          <p className="text-xs leading-5 text-ink-subtle">
            {m.advanced_ssh_default_user()} <strong>root</strong>.{" "}
            {!sshKey?.trim() && m.advanced_ssh_key_required_warning()}
          </p>
        </div>
      </SettingsSection>
      <div className="flex items-center gap-x-2">
        <Button
          size="SM"
          theme="primary"
          text={m.advanced_update_ssh_key_button()}
          onClick={save}
        />
        <LinkButton size="SM" theme="blank" text={m.back()} to=".." />
      </div>
    </>
  );
}
