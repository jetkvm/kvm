import { LuCopy } from "react-icons/lu";
import { CheckCircleIcon, ExclamationTriangleIcon } from "@heroicons/react/24/solid";
import { CheckIcon, XCircleIcon } from "@heroicons/react/16/solid";

import { m } from "@localizations/messages.js";
import { useUiStore } from "@hooks/stores";
import { Metric } from "@components/Metric";
import { SettingsSectionHeader } from "@components/SettingsSectionHeader";
import SidebarHeader from "@components/SidebarHeader";
import { GridCard } from "@components/Card";
import { Button } from "@components/Button";
import BarSpinner from "@components/BarSpinner";
import { useCopyToClipboard } from "@components/useCopyToClipBoard";
import notifications from "@/notifications";
import { cx } from "@/cva.config";
import { assess, questionNames, reportText, type Verdict } from "@/connection/quality";
import { useConnectionStatsStore } from "@/connection/store";

function Checks({ verdict }: { verdict: Verdict }) {
  const names = questionNames();
  const stoppedAt = verdict.status === "problem" ? verdict.question : names.length + 1;
  return (
    <ul className="space-y-1 text-[13px]">
      {names.map((name, index) => {
        const question = index + 1;
        const passed = verdict.status !== "waiting" && question < stoppedAt;
        const failed = question === stoppedAt;
        return (
          <li
            key={name}
            className={cx(
              "flex items-center gap-x-2",
              passed && "text-slate-600 dark:text-slate-400",
              failed && "font-semibold text-black dark:text-white",
              !passed && !failed && "text-slate-400 dark:text-slate-500",
            )}
          >
            <span className="flex h-4 w-4 shrink-0 items-center justify-center">
              {passed && <CheckIcon className="h-3.5 w-3.5 text-green-600 dark:text-green-500" />}
              {failed && <XCircleIcon className="h-4 w-4 text-red-600 dark:text-red-500" />}
              {!passed && !failed && (
                <span className="h-1 w-1 rounded-full bg-slate-300 dark:bg-slate-600" />
              )}
            </span>
            {name}
          </li>
        );
      })}
    </ul>
  );
}

function VerdictCard({ verdict }: { verdict: Verdict }) {
  return (
    <GridCard>
      <div
        className="space-y-3 p-4 text-sm"
        data-testid="connection-verdict"
        data-status={verdict.status}
        data-question={verdict.status === "problem" ? verdict.question : undefined}
      >
        <div className="flex items-start gap-x-2">
          <span className="mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center">
            {verdict.status === "waiting" && (
              <BarSpinner className="h-4 w-4 text-slate-600 dark:text-slate-300" />
            )}
            {verdict.status === "good" && (
              <CheckCircleIcon className="h-5 w-5 text-green-600 dark:text-green-500" />
            )}
            {verdict.status === "problem" && (
              <ExclamationTriangleIcon className="h-5 w-5 text-amber-500" />
            )}
          </span>
          <div className="space-y-1">
            <div className="text-base font-semibold text-black dark:text-white">
              {verdict.status === "waiting" && m.connection_quality_waiting_title()}
              {verdict.status === "good" && m.connection_quality_good_title()}
              {verdict.status === "problem" && verdict.title}
            </div>
            <p className="leading-relaxed text-slate-700 dark:text-slate-300">
              {verdict.status === "waiting" && m.connection_quality_waiting_summary()}
              {verdict.status === "good" && m.connection_quality_good_summary()}
              {verdict.status === "problem" && verdict.summary}
            </p>
          </div>
        </div>

        {verdict.status === "problem" && (
          <ol className="space-y-2">
            {verdict.steps.map((step, index) => (
              <li key={step} className="flex gap-x-3">
                <span className="mt-px flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full bg-blue-700 text-[11px] font-semibold text-white dark:bg-blue-600">
                  {index + 1}
                </span>
                <span className="text-black dark:text-white">{step}</span>
              </li>
            ))}
          </ol>
        )}

        <Checks verdict={verdict} />
      </div>
    </GridCard>
  );
}

function Fact({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-center justify-between gap-x-4 py-1.5 text-sm">
      <span className="text-slate-600 dark:text-slate-400">{label}</span>
      <span className="truncate font-mono text-xs text-black select-all dark:text-white">
        {value}
      </span>
    </div>
  );
}

export default function ConnectionStatsSidebar() {
  const setSidebarView = useUiStore(state => state.setSidebarView);
  const points = useConnectionStatsStore(state => state.points);
  const last = useConnectionStatsStore(state => state.last);
  const { copy } = useCopyToClipboard();

  const verdict = assess(points, last?.relayed ?? false);
  const kbps = points.at(-1)?.kbps;
  const ms = m.connection_stats_unit_milliseconds();

  const copyReport = async () => {
    if (await copy(reportText(points, last, verdict))) {
      notifications.success(m.connection_stats_copy_report_success());
    } else {
      notifications.error(m.connection_stats_copy_report_error());
    }
  };

  return (
    <div className="grid h-full grid-rows-(--grid-headerBody) shadow-xs">
      <SidebarHeader title={m.connection_stats_sidebar()} setSidebarView={setSidebarView} />
      <div className="h-full space-y-8 overflow-y-scroll bg-white px-4 py-4 pb-8 dark:bg-slate-900">
        <div className="space-y-3">
          <VerdictCard verdict={verdict} />
          <div className="divide-y divide-slate-800/10 dark:divide-slate-300/10">
            <Fact
              label={m.connection_stats_path()}
              value={
                !last
                  ? "-"
                  : last.relayed
                    ? m.connection_stats_path_relayed()
                    : m.connection_stats_path_direct()
              }
            />
            <Fact
              label={m.connection_stats_remote_ip_address()}
              value={last?.remoteAddress ?? "-"}
            />
            <Fact
              label={m.connection_stats_video_format()}
              value={
                last?.codec && last.width && last.height
                  ? `${last.codec} ${last.width}x${last.height}`
                  : "-"
              }
            />
            <Fact
              label={m.connection_stats_bitrate()}
              value={
                kbps == null ? "-" : `${Math.round(kbps)}${m.connection_stats_unit_kilobits()}`
              }
            />
          </div>
          <Button
            size="SM"
            theme="light"
            LeadingIcon={LuCopy}
            text={m.connection_stats_copy_report()}
            onClick={copyReport}
          />
        </div>

        <div className="space-y-3">
          <SettingsSectionHeader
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
          <SettingsSectionHeader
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
