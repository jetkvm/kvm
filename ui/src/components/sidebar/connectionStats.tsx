import { CopyIcon } from "@phosphor-icons/react/Copy";
import { CheckCircleIcon } from "@phosphor-icons/react/CheckCircle";
import { WarningIcon } from "@phosphor-icons/react/Warning";

import { m } from "@localizations/messages.js";
import { useUiStore } from "@hooks/stores";
import { Button } from "@components/Button";
import { CheckMark, type CheckState, checkTone } from "@components/CheckList";
import { Metric } from "@components/Metric";
import { SettingsSection } from "@components/SettingsSection";
import SidebarHeader from "@components/SidebarHeader";
import { ScreenHeading } from "@components/VideoScreen";
import { useCopyToClipboard } from "@components/useCopyToClipBoard";
import notifications from "@/notifications";
import { cx } from "@/cva.config";
import { assess, type Point, questionNames, reportText, type Verdict } from "@/connection/quality";
import { useConnectionStatsStore } from "@/connection/store";

function Row({ label, value, state }: { label: string; value: string; state?: CheckState }) {
  return (
    <div className="flex items-center justify-between gap-x-4 text-[13px] leading-5">
      <span
        className={cx("flex min-w-0 items-center gap-x-2", state ? checkTone(state) : "text-ink")}
      >
        {state && <CheckMark state={state} />}
        <span className="truncate">{label}</span>
      </span>
      <span className="shrink-0 truncate text-ink-muted tabular-nums select-all">{value}</span>
    </div>
  );
}

const measured = (value: number | null | undefined, unit: string, digits = 0) =>
  value == null ? "" : `${value.toFixed(digits)}${unit}`;

function droppedPercent(point: Point | undefined) {
  if (!point || point.decoded + point.dropped === 0) return null;
  return (point.dropped / (point.decoded + point.dropped)) * 100;
}

function VerdictSummary({ verdict, latest }: { verdict: Verdict; latest: Point | undefined }) {
  const names = questionNames();
  const stoppedAt = verdict.status === "problem" ? verdict.question : Infinity;
  const ms = m.connection_stats_unit_milliseconds();
  const percent = m.connection_stats_unit_percent();
  const values = [
    measured(latest?.rttMs, ms),
    measured(latest?.lossPercent, percent, 1),
    measured(latest?.jitterMs, ms),
    measured(droppedPercent(latest), percent),
  ];

  return (
    <div
      className="space-y-4"
      data-testid="connection-verdict"
      data-status={verdict.status}
      data-question={verdict.status === "problem" ? verdict.question : undefined}
    >
      {verdict.status === "waiting" && (
        <ScreenHeading
          busy
          title={m.connection_quality_waiting_title()}
          description={m.connection_quality_waiting_summary()}
        />
      )}
      {verdict.status === "good" && (
        <ScreenHeading
          Icon={CheckCircleIcon}
          tone="ok"
          title={m.connection_quality_good_title()}
          description={m.connection_quality_good_summary()}
        />
      )}
      {verdict.status === "problem" && (
        <ScreenHeading Icon={WarningIcon} title={verdict.title} description={verdict.summary} />
      )}

      {verdict.status === "problem" && (
        <ol className="divide-y divide-line rounded-xl bg-surface">
          {verdict.steps.map((step, index) => (
            <li key={step} className="flex gap-x-3 px-4 py-3">
              <span className="mt-px flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full bg-surface-strong text-[11px] font-medium text-ink-muted tabular-nums">
                {index + 1}
              </span>
              <span className="text-[13px] leading-5 text-ink">{step}</span>
            </li>
          ))}
        </ol>
      )}

      <SettingsSection className="*:py-2.5 md:*:py-2.5">
        {names.map((name, index) => {
          const question = index + 1;
          const state: CheckState =
            verdict.status === "waiting" || question > stoppedAt
              ? "pending"
              : question < stoppedAt
                ? "passed"
                : "failed";
          return <Row key={name} label={name} value={values[index]} state={state} />;
        })}
      </SettingsSection>
    </div>
  );
}

function Heading({ title, description }: { title: string; description: string }) {
  return (
    <div className="px-1">
      <h3 className="text-[15px] leading-6 font-semibold text-ink md:text-sm md:leading-5">
        {title}
      </h3>
      <p className="text-[13px] leading-5 text-ink-subtle md:text-[12.5px]">{description}</p>
    </div>
  );
}

export default function ConnectionStatsSidebar() {
  const setConnectionStatsOpen = useUiStore(state => state.setConnectionStatsOpen);
  const points = useConnectionStatsStore(state => state.points);
  const last = useConnectionStatsStore(state => state.last);
  const { copy } = useCopyToClipboard();

  const verdict = assess(points, last?.relayed ?? false);
  const latest = points.at(-1);
  const kbps = latest?.kbps;
  const ms = m.connection_stats_unit_milliseconds();

  const copyReport = async () => {
    if (await copy(reportText(points, last, verdict))) {
      notifications.success(m.connection_stats_copy_report_success());
    } else {
      notifications.error(m.connection_stats_copy_report_error());
    }
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col bg-column">
      <SidebarHeader
        title={m.connection_stats_sidebar()}
        onClose={() => setConnectionStatsOpen(false)}
        action={
          <Button
            size="XS"
            theme="blank"
            LeadingIcon={CopyIcon}
            text={m.connection_stats_copy_report()}
            onClick={copyReport}
          />
        }
      />
      <div className="min-h-0 flex-1 space-y-8 overflow-y-auto px-5 pt-2 pb-8 md:pt-5">
        <div className="space-y-4">
          <VerdictSummary verdict={verdict} latest={latest} />
          <SettingsSection className="*:py-2.5 md:*:py-2.5">
            <Row
              label={m.connection_stats_path()}
              value={
                !last
                  ? "-"
                  : last.relayed
                    ? m.connection_stats_path_relayed()
                    : m.connection_stats_path_direct()
              }
            />
            <Row
              label={m.connection_stats_remote_ip_address()}
              value={last?.remoteAddress ?? "-"}
            />
            <Row
              label={m.connection_stats_video_format()}
              value={
                last?.codec && last.width && last.height
                  ? `${last.codec} ${last.width}x${last.height}`
                  : "-"
              }
            />
            <Row
              label={m.connection_stats_bitrate()}
              value={
                kbps == null ? "-" : `${Math.round(kbps)}${m.connection_stats_unit_kilobits()}`
              }
            />
          </SettingsSection>
        </div>

        <div className="space-y-3">
          <Heading
            title={m.connection_stats_connection()}
            description={m.connection_stats_connection_description()}
          />
          <Metric
            title={m.connection_stats_round_trip_time()}
            description={m.connection_stats_round_trip_time_description()}
            points={points}
            metric="rttMs"
            minTop={50}
            unit={ms}
          />
          <Metric
            title={m.connection_stats_packet_loss()}
            description={m.connection_stats_packet_loss_description()}
            points={points}
            metric="lossPercent"
            minTop={5}
            unit={m.connection_stats_unit_percent()}
          />
          <Metric
            title={m.connection_stats_network_stability()}
            description={m.connection_stats_network_stability_description()}
            points={points}
            metric="jitterMs"
            minTop={10}
            unit={ms}
          />
        </div>

        <div className="space-y-3">
          <Heading
            title={m.connection_stats_video()}
            description={m.connection_stats_video_description()}
          />
          <Metric
            title={m.connection_stats_frames_per_second()}
            description={m.connection_stats_frames_per_second_description()}
            points={points}
            metric="fps"
            minTop={60}
            unit={m.connection_stats_unit_frames_per_second()}
          />
          <Metric
            title={m.connection_stats_bitrate()}
            description={m.connection_stats_bitrate_description()}
            points={points}
            metric="kbps"
            minTop={1000}
            unit={m.connection_stats_unit_kilobits()}
          />
          <Metric
            title={m.connection_stats_playback_delay()}
            description={m.connection_stats_playback_delay_description()}
            points={points}
            metric="playbackDelayMs"
            minTop={30}
            unit={ms}
          />
        </div>
      </div>
    </div>
  );
}
