import { useCallback, useEffect, useState } from "react";

import { useSettingsStore } from "@hooks/stores";
import { useJsonRpc } from "@hooks/useJsonRpc";
import useKeyboardLayout, { loadKeyboardLayout } from "@hooks/useKeyboardLayout";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import type { KeyboardLayoutInfo } from "@/keyboardLayouts";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

export function KeyboardSettings() {
  const { showPressedKeys, setShowPressedKeys } = useSettingsStore();
  const selectedKeyboard = useKeyboardLayout();
  const [layouts, setLayouts] = useState<KeyboardLayoutInfo[]>([]);

  const { send } = useJsonRpc();

  useEffect(() => {
    send("getKeyboardLayouts", {}, resp => {
      if ("error" in resp) return;
      setLayouts(resp.result as KeyboardLayoutInfo[]);
    });
  }, [send]);

  const onKeyboardLayoutChange = useCallback(
    (id: string) => {
      send("setKeyboardLayout", { layout: id }, resp => {
        if ("error" in resp) {
          notifications.error(
            m.keyboard_layout_error({ error: resp.error.data || m.unknown_error() }),
          );
          return;
        }
        notifications.success(m.keyboard_layout_success({ layout: id }));
        loadKeyboardLayout().catch(error =>
          notifications.error(m.keyboard_layout_error({ error: String(error) })),
        );
      });
    },
    [send],
  );

  return (
    <SettingsSection title={m.keyboard_title()}>
      <SettingsItem title={m.keyboard_layout_title()} description={m.keyboard_layout_description()}>
        <Select
          size="SM"
          value={selectedKeyboard?.id ?? ""}
          onChange={onKeyboardLayoutChange}
          options={layouts.map(layout => ({ label: layout.name, value: layout.id }))}
        />
      </SettingsItem>
      <SettingsItem
        title={m.keyboard_show_pressed_keys_title()}
        description={m.keyboard_show_pressed_keys_description()}
      >
        <Switch checked={showPressedKeys} onChange={e => setShowPressedKeys(e.target.checked)} />
      </SettingsItem>
    </SettingsSection>
  );
}
