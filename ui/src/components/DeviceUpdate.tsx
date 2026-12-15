import { Button } from "@components/Button";
import LoadingSpinner from "@components/LoadingSpinner";
import { SettingsItem } from "@components/SettingsItem";
import UpdatingStatusCard from "@components/UpdatingStatusCard";
import { type UpdateView, useDeviceUpdate } from "@hooks/useDeviceUpdate";
import { m } from "@localizations/messages.js";

const TITLES: Record<UpdateView, () => string> = {
  idle: () => "JetKVM",
  checking: () => "JetKVM",
  upToDate: m.general_update_up_to_date_title,
  available: m.general_update_available_title,
  updating: m.general_update_updating_title,
  updated: m.general_update_completed_title,
  failed: m.general_update_error_title,
};

export function DeviceUpdate({
  checkOnOpen = false,
  preRelease,
  channelPending = false,
}: {
  checkOnOpen?: boolean;
  preRelease?: boolean;
  channelPending?: boolean;
}) {
  const {
    view,
    check,
    start,
    checkError,
    otaState,
    appVersion,
    systemVersion,
    nextApp,
    nextSystem,
    offered,
    parts,
    rebooting,
  } = useDeviceUpdate(checkOnOpen, preRelease);
  const version = (current: string | null, next: string | undefined) =>
    next ? `${current ?? ""} → ${next}` : (current ?? m.loading());

  return (
    <>
      <SettingsItem
        title={TITLES[view]()}
        description={
          <>
            {view !== "updating" && (
              <>
                {appVersion !== "" && (
                  <span className="block tabular-nums">
                    {m.general_app_version({ version: version(appVersion, nextApp) })}
                  </span>
                )}
                <span className="block tabular-nums">
                  {m.general_system_version({ version: version(systemVersion, nextSystem) })}
                </span>
              </>
            )}
            {view === "updating" && (
              <span className="block">{m.general_update_updating_description()}</span>
            )}
            {offered?.willDisableAutoUpdate && (
              <span className="block text-danger-ink">
                {m.general_update_will_disable_auto_update_description()}
              </span>
            )}
            {view === "failed" && (
              <span role="alert" className="block text-danger-ink">
                {checkError ?? otaState.error}
              </span>
            )}
          </>
        }
        action={
          view === "updating" ? undefined : view === "available" ? (
            <Button
              size="SM"
              theme="primary"
              text={m.general_update_now_button()}
              disabled={channelPending}
              onClick={start}
              data-testid="update-now-button"
            />
          ) : (
            <Button
              size="SM"
              theme="light"
              text={view === "failed" ? m.retry() : m.general_check_for_updates()}
              loading={view === "checking"}
              disabled={view === "checking"}
              onClick={check}
            />
          )
        }
      />
      {view === "updating" &&
        (rebooting || parts.length === 0 ? (
          <div className="flex items-center gap-x-2.5 text-[13px] leading-5 text-ink-muted">
            <LoadingSpinner className="size-4 text-accent-ink" />
            {rebooting ? m.general_update_rebooting() : m.general_update_status_fetching()}
          </div>
        ) : (
          parts.map(({ label, id, part }) => (
            <UpdatingStatusCard key={id} label={label} part={part} testIdPrefix={id} />
          ))
        ))}
    </>
  );
}
