import { useCallback, useEffect, useState } from "react";
import { ArrowCounterClockwiseIcon } from "@phosphor-icons/react/ArrowCounterClockwise";
import { HardDriveIcon } from "@phosphor-icons/react/HardDrive";
import { PowerIcon } from "@phosphor-icons/react/Power";
import { WarningIcon } from "@phosphor-icons/react/Warning";

import { m } from "@localizations/messages.js";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { Button } from "@components/Button";
import { InlineError } from "@components/InlineError";
import LoadingSpinner from "@components/LoadingSpinner";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { cx } from "@/cva.config";

const LONG_PRESS_DURATION = 3000; // 3 seconds for long press

interface ATXState {
  power: boolean;
  hdd: boolean;
  responding?: boolean;
}

const errorText = (resp: { error: { data?: string; message: string } }) =>
  resp.error.data || resp.error.message || m.unknown_error();

export function ATXPowerControl() {
  const [isPowerPressed, setIsPowerPressed] = useState(false);
  const [powerPressTimer, setPowerPressTimer] = useState<ReturnType<typeof setTimeout> | null>(
    null,
  );
  const [atxState, setAtxState] = useState<ATXState | null>(null);
  const [error, setError] = useState<string | null>(null);

  const { send } = useJsonRpc(function onRequest(resp) {
    if (resp.method === "atxState") {
      setAtxState(resp.params as ATXState);
    }
  });

  const loadState = useCallback(() => {
    send("getATXState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        setError(m.atx_power_control_get_state_error({ error: errorText(resp) }));
        return;
      }
      setError(null);
      setAtxState(resp.result as ATXState);
    });
  }, [send]);

  useEffect(loadState, [loadState]);

  const sendAction = (action: string, label: string, done?: () => void) => {
    send("setATXPowerAction", { action }, (resp: JsonRpcResponse) => {
      setError(
        "error" in resp
          ? m.atx_power_control_send_action_error({ action: label, error: errorText(resp) })
          : null,
      );
      done?.();
    });
  };

  const handlePowerPress = (pressed: boolean) => {
    if (!pressed && !isPowerPressed) return;

    setIsPowerPressed(pressed);

    if (pressed) {
      const timer = setTimeout(() => {
        sendAction("power-long", m.atx_power_control_long_power_button(), () =>
          setIsPowerPressed(false),
        );
      }, LONG_PRESS_DURATION);

      setPowerPressTimer(timer);
    } else if (powerPressTimer) {
      clearTimeout(powerPressTimer);
      setPowerPressTimer(null);
      sendAction("power-short", m.atx_power_control_short_power_button());
    }
  };

  // Cleanup timer on unmount
  useEffect(() => {
    return () => {
      if (powerPressTimer) {
        clearTimeout(powerPressTimer);
      }
    };
  }, [powerPressTimer]);

  return (
    <div className="space-y-4">
      <SettingsPageHeader
        title={m.extensions_atx_power_control()}
        description={m.extensions_atx_power_control_description()}
      />

      {atxState === null && error ? (
        <SettingsSection>
          <InlineError text={error} onRetry={loadState} />
        </SettingsSection>
      ) : atxState === null ? (
        <div className="flex min-h-[120px] items-center justify-center rounded-xl bg-surface">
          <LoadingSpinner className="size-5 text-accent-ink" />
        </div>
      ) : (
        <SettingsSection>
          <div className="space-y-2">
            <div className="flex items-center gap-2">
              <Button
                size="SM"
                theme="light"
                LeadingIcon={PowerIcon}
                text={m.atx_power_control_power_button()}
                onMouseDown={() => handlePowerPress(true)}
                onMouseUp={() => handlePowerPress(false)}
                onMouseLeave={() => handlePowerPress(false)}
                className={isPowerPressed ? "opacity-75" : ""}
              />
              <Button
                size="SM"
                theme="light"
                LeadingIcon={ArrowCounterClockwiseIcon}
                text={m.atx_power_control_reset_button()}
                onClick={() => sendAction("reset", m.atx_power_control_reset_button())}
              />
            </div>
            <p className="text-xs leading-4 text-ink-subtle">{m.atx_power_control_hold_hint()}</p>
          </div>

          <div className="flex items-center gap-x-5 text-[13px] leading-5 text-ink-muted">
            <span className="flex items-center gap-x-1.5">
              <PowerIcon
                weight="bold"
                className={cx("size-4", atxState.power ? "text-green-600" : "text-ink-faint")}
              />
              {m.atx_power_control_power_led()}
            </span>
            <span className="flex items-center gap-x-1.5">
              <HardDriveIcon
                weight="bold"
                className={cx("size-4", atxState.hdd ? "text-accent-ink" : "text-ink-faint")}
              />
              {m.atx_power_control_hdd_led()}
            </span>
          </div>

          {error && <InlineError text={error} />}

          {atxState.responding === false && (
            <div className="flex items-start gap-x-2">
              <WarningIcon
                weight="fill"
                className="mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400"
              />
              <div className="space-y-0.5">
                <p className="text-[13px] leading-5 font-medium text-ink">
                  {m.atx_power_control_board_not_responding()}
                </p>
                <p className="text-[12.5px] leading-[18px] text-ink-muted">
                  {m.atx_power_control_board_not_responding_hint()}
                </p>
              </div>
            </div>
          )}
        </SettingsSection>
      )}
    </div>
  );
}
