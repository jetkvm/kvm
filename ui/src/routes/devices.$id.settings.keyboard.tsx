import { useCallback, useEffect, useState } from "react";

import { TargetSystem, useSettingsStore, useVideoStore } from "@hooks/stores";
import { useJsonRpc } from "@hooks/useJsonRpc";
import useKeyboardLayout, { loadKeyboardLayout } from "@hooks/useKeyboardLayout";
import { Checkbox } from "@components/Checkbox";
import { SelectMenuBasic } from "@components/SelectMenuBasic";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import type { KeyboardLayoutInfo } from "@/keyboardLayouts";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

const targetSystems: { label: string; value: TargetSystem }[] = [
  { label: "Windows", value: "windows" },
  { label: "Linux", value: "linux" },
  { label: "macOS", value: "macos" },
];

export default function SettingsKeyboardRoute() {
  const { showPressedKeys, setShowPressedKeys, typeByCharacter, setTypeByCharacter } =
    useSettingsStore();
  const selectedKeyboard = useKeyboardLayout();
  const [layouts, setLayouts] = useState<KeyboardLayoutInfo[]>([]);
  const [targetSystem, setTargetSystem] = useState<TargetSystem | null>(null);
  const reportedSystem = useVideoStore(state => state.osServices.os);

  const { send } = useJsonRpc();

  useEffect(() => {
    send("getKeyboardLayouts", {}, resp => {
      if ("error" in resp) return;
      setLayouts(resp.result as KeyboardLayoutInfo[]);
    });
    send("getKeyboardTargetSystem", {}, resp => {
      if ("error" in resp) return;
      setTargetSystem(resp.result as TargetSystem);
    });
  }, [send]);

  const onTargetSystemChange = useCallback(
    (e: React.ChangeEvent<HTMLSelectElement>) => {
      const system = e.target.value as TargetSystem;
      send("setKeyboardTargetSystem", { system }, resp => {
        if ("error" in resp) {
          notifications.error(
            m.keyboard_target_system_error({ error: resp.error.data || m.unknown_error() }),
          );
          return;
        }
        setTargetSystem(system);
        loadKeyboardLayout().catch(error =>
          notifications.error(m.keyboard_layout_error({ error: String(error) })),
        );
      });
    },
    [send],
  );

  const onKeyboardLayoutChange = useCallback(
    (e: React.ChangeEvent<HTMLSelectElement>) => {
      const id = e.target.value;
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
    <div className="space-y-4">
      <SettingsPageHeader title={m.keyboard_title()} description={m.keyboard_description()} />

      <div className="space-y-4">
        <SettingsItem
          title={m.keyboard_layout_title()}
          description={m.keyboard_layout_description()}
        >
          <SelectMenuBasic
            size="SM"
            label=""
            fullWidth
            value={selectedKeyboard?.id ?? ""}
            onChange={onKeyboardLayoutChange}
            options={layouts.map(layout => ({ label: layout.name, value: layout.id }))}
          />
        </SettingsItem>
        <SettingsItem
          title={m.keyboard_target_system_title()}
          description={
            reportedSystem
              ? m.keyboard_target_system_reported()
              : m.keyboard_target_system_description()
          }
        >
          <SelectMenuBasic
            size="SM"
            label=""
            fullWidth
            disabled={!!reportedSystem || targetSystem === null}
            value={reportedSystem ?? targetSystem ?? ""}
            onChange={onTargetSystemChange}
            options={targetSystems}
          />
        </SettingsItem>
        <p className="text-xs text-slate-600 dark:text-slate-400">
          {m.keyboard_layout_long_description()}
        </p>
      </div>

      <div className="space-y-4">
        <SettingsItem
          title={m.keyboard_type_by_character_title()}
          description={m.keyboard_type_by_character_description()}
        >
          <Checkbox
            checked={typeByCharacter}
            onChange={e => setTypeByCharacter(e.target.checked)}
          />
        </SettingsItem>
      </div>

      <div className="space-y-4">
        <SettingsItem
          title={m.keyboard_show_pressed_keys_title()}
          description={m.keyboard_show_pressed_keys_description()}
        >
          <Checkbox
            checked={showPressedKeys}
            onChange={e => setShowPressedKeys(e.target.checked)}
          />
        </SettingsItem>
      </div>
    </div>
  );
}
