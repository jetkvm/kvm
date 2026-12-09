import { useCallback, useEffect, useState } from "react";
import { PowerIcon } from "@phosphor-icons/react/Power";

import { m } from "@localizations/messages.js";
import { JsonRpcResponse, useJsonRpc } from "@/hooks/useJsonRpc";
import { Button } from "@components/Button";
import { InlineError } from "@components/InlineError";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import LoadingSpinner from "@components/LoadingSpinner";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";

interface DCPowerState {
  isOn: boolean;
  voltage: number;
  current: number;
  power: number;
  restoreState: number;
}

const errorText = (resp: { error: { data?: string; message: string } }) =>
  resp.error.data || resp.error.message || m.unknown_error();

export function DCPowerControl() {
  const { send } = useJsonRpc();
  const [powerState, setPowerState] = useState<DCPowerState | null>(null);
  const [readError, setReadError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const error = actionError ?? readError;

  const getDCPowerState = useCallback(() => {
    send("getDCPowerState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        setReadError(m.dc_power_control_get_state_error({ error: errorText(resp) }));
        return;
      }
      setReadError(null);
      setPowerState(resp.result as DCPowerState);
    });
  }, [send]);

  const handlePowerToggle = (enabled: boolean) => {
    send("setDCPowerState", { enabled }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        setActionError(
          m.dc_power_control_set_power_state_error({ enabled, error: errorText(resp) }),
        );
        return;
      }
      setActionError(null);
      getDCPowerState();
    });
  };
  const handleRestoreChange = (state: number) => {
    send("setDCRestoreState", { state }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        setActionError(
          m.dc_power_control_set_restore_state_error({ state, error: errorText(resp) }),
        );
        return;
      }
      setActionError(null);
      getDCPowerState();
    });
  };

  useEffect(() => {
    getDCPowerState();
    // Set up polling interval to update status
    const interval = setInterval(getDCPowerState, 1000);
    return () => clearInterval(interval);
  }, [getDCPowerState]);

  return (
    <div className="space-y-4">
      <SettingsPageHeader
        title={m.extensions_dc_power_control()}
        description={m.extensions_dc_power_control_description()}
      />

      {powerState === null && error ? (
        <SettingsSection>
          <InlineError text={error} />
        </SettingsSection>
      ) : powerState === null ? (
        <div className="flex min-h-[160px] items-center justify-center rounded-xl bg-surface">
          <LoadingSpinner className="size-5 text-accent-ink" />
        </div>
      ) : (
        <SettingsSection>
          <div className="flex items-center gap-2">
            <Button
              size="SM"
              theme="light"
              LeadingIcon={PowerIcon}
              text={m.dc_power_control_power_on_button()}
              onClick={() => handlePowerToggle(true)}
              disabled={powerState.isOn}
            />
            <Button
              size="SM"
              theme="light"
              LeadingIcon={PowerIcon}
              text={m.dc_power_control_power_off_button()}
              disabled={!powerState.isOn}
              onClick={() => handlePowerToggle(false)}
            />
          </div>
          {error && <InlineError text={error} />}
          {powerState.restoreState > -1 ? (
            <SettingsItem size="SM" title={m.dc_power_control_restore_power_state()}>
              <Select
                size="SM"
                value={powerState.restoreState.toString()}
                onChange={next => handleRestoreChange(parseInt(next))}
                options={[
                  { value: "0", label: m.dc_power_control_power_off_state() },
                  { value: "1", label: m.dc_power_control_power_on_state() },
                  { value: "2", label: m.dc_power_control_restore_last_state() },
                ]}
              />
            </SettingsItem>
          ) : null}
          <dl className="grid grid-cols-3 gap-3">
            <div className="space-y-0.5">
              <dt className="text-xs leading-4 text-ink-subtle">{m.dc_power_control_voltage()}</dt>
              <dd className="text-[13px] leading-5 font-medium text-ink tabular-nums">
                {powerState.voltage.toFixed(1)}&nbsp;{m.dc_power_control_voltage_unit()}
              </dd>
            </div>
            <div className="space-y-0.5">
              <dt className="text-xs leading-4 text-ink-subtle">{m.dc_power_control_current()}</dt>
              <dd className="text-[13px] leading-5 font-medium text-ink tabular-nums">
                {powerState.current.toFixed(1)}&nbsp;{m.dc_power_control_current_unit()}
              </dd>
            </div>
            <div className="space-y-0.5">
              <dt className="text-xs leading-4 text-ink-subtle">{m.dc_power_control_power()}</dt>
              <dd className="text-[13px] leading-5 font-medium text-ink tabular-nums">
                {powerState.power.toFixed(1)}&nbsp;{m.dc_power_control_power_unit()}
              </dd>
            </div>
          </dl>
        </SettingsSection>
      )}
    </div>
  );
}
