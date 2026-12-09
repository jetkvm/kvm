import { ArrowsClockwiseIcon } from "@phosphor-icons/react/ArrowsClockwise";
import { WarningIcon } from "@phosphor-icons/react/Warning";

import { Button, LinkButton } from "@components/Button";
import ExtLink from "@components/ExtLink";
import { GitHubIcon } from "@components/Icons";
import { CheckList, type CheckState } from "@components/CheckList";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import { ScreenHeading, ScreenStatus, VideoScreen } from "@components/VideoScreen";
import { cx } from "@/cva.config";
import { questionNames, type CardAction, type Diagnosis, type Step } from "@/diagnosis/diagnose";
import { m } from "@localizations/messages.js";

const ISSUE_URL = "https://github.com/jetkvm/kvm/issues/new/choose";
const FIRST_TIMED_QUESTION = 3;

const stepsHeading = {
  certain: m.diagnosis_steps_certain,
  try_first: m.diagnosis_steps_try_first,
  issue: () => null,
};

const actionLabels: Partial<Record<CardAction, () => string>> = {
  wake: m.diagnosis_action_wake,
  play: m.diagnosis_action_play,
  restoreEdid: m.diagnosis_action_restore,
  update: m.diagnosis_action_check_updates,
  restart: m.diagnosis_action_restart,
  videoSettings: m.diagnosis_action_video_settings,
  edidSweep: m.diagnosis_action_start,
};

const issueHeading = {
  certain: m.diagnosis_if_nothing_works,
  try_first: m.diagnosis_if_nothing_works,
  issue: m.diagnosis_cause_unknown,
};

interface Busy {
  action: CardAction;
  text: string;
}

interface DiagnosisCardProps {
  diagnosis: Diagnosis;
  onAction?: (action: CardAction) => void;
  busy?: Busy;
}

function Inline({ text }: { text: string }) {
  return text.split("`").map((part, index) =>
    index % 2 === 1 ? (
      <code
        key={index}
        className="rounded-sm bg-surface-strong px-1 py-0.5 font-mono text-[12px] whitespace-nowrap text-ink select-all"
      >
        {part}
      </code>
    ) : (
      part
    ),
  );
}

function Steps({
  steps,
  onAction,
  busy,
}: {
  steps: Step[];
  onAction?: (action: CardAction) => void;
  busy?: Busy;
}) {
  let number = 0;
  return (
    <ol className="divide-y divide-line rounded-xl bg-surface">
      {steps.map(step => {
        if (!step.alternative) number += 1;
        return (
          <li key={step.title} className="flex gap-x-3 px-4 py-3">
            <span
              className={cx(
                "mt-px flex h-5 min-w-5 shrink-0 items-center justify-center rounded-full text-[11px] font-medium tabular-nums",
                step.alternative ? "text-ink-subtle" : "bg-surface-strong text-ink-muted",
              )}
            >
              {step.alternative ? m.diagnosis_step_or() : number}
            </span>
            <div className="min-w-0 space-y-1">
              <div className="text-[13px] leading-5 font-medium text-ink">{step.title}</div>
              {(step.detail || step.link) && (
                <p className="text-[12.5px] leading-5 text-ink-muted">
                  {step.detail && <Inline text={step.detail} />}
                  {step.detail && step.link && " "}
                  {step.link && (
                    <ExtLink
                      href={step.link.href}
                      className="font-medium whitespace-nowrap text-accent-ink hover:underline"
                    >
                      {step.link.label}
                    </ExtLink>
                  )}
                </p>
              )}
              {step.action && onAction && (
                <div className="flex items-center gap-x-2 pt-1">
                  <Button
                    size="XS"
                    theme="light"
                    text={actionLabels[step.action]?.()}
                    loading={busy?.action === step.action}
                    disabled={!!busy}
                    onClick={() => onAction(step.action!)}
                  />
                  {busy?.action === step.action && busy.text && (
                    <span className="text-xs text-ink-subtle">{busy.text}</span>
                  )}
                </div>
              )}
            </div>
          </li>
        );
      })}
    </ol>
  );
}

function Checks({ diagnosis }: { diagnosis: Diagnosis }) {
  const stoppedAt = diagnosis.status === "ok" ? Infinity : diagnosis.question;
  return (
    <CheckList
      items={questionNames().map((name, index) => {
        const question = index + 1;
        const state: CheckState =
          question < stoppedAt
            ? "passed"
            : question > stoppedAt
              ? "pending"
              : diagnosis.status === "waiting"
                ? "running"
                : "failed";
        return { name, state };
      })}
    />
  );
}

function Body({
  diagnosis,
  onAction,
  busy,
}: Omit<DiagnosisCardProps, "diagnosis"> & {
  diagnosis: Extract<Diagnosis, { status: "failed" }>;
}) {
  const reconnect = (headline: boolean) =>
    diagnosis.canReconnect &&
    onAction && (
      <Button
        size={headline ? "XS" : "SM"}
        theme={headline ? "blank" : "light"}
        text={m.diagnosis_reconnect()}
        LeadingIcon={ArrowsClockwiseIcon}
        onClick={() => onAction("reconnect")}
      />
    );
  const hasSteps = diagnosis.steps.length > 0;

  return (
    <div className="space-y-5">
      <ScreenHeading Icon={WarningIcon} title={diagnosis.title} description={diagnosis.summary} />

      {hasSteps && (
        <div className="space-y-2">
          <div className="flex min-h-6 items-center justify-between gap-x-3 px-1">
            <h3 className="text-xs font-medium text-ink-subtle">
              {stepsHeading[diagnosis.level]()}
            </h3>
            {reconnect(true)}
          </div>
          <Steps steps={diagnosis.steps} onAction={onAction} busy={busy} />
        </div>
      )}

      <SettingsSection>
        <SettingsItem
          title={issueHeading[diagnosis.level]()}
          description={m.diagnosis_report_on_github()}
          action={
            <div className="flex items-center gap-x-2">
              {!hasSteps && reconnect(false)}
              <LinkButton
                to={ISSUE_URL}
                theme="light"
                text={m.diagnosis_create_issue()}
                LeadingIcon={GitHubIcon}
                size="SM"
                disabled={!!busy}
              />
            </div>
          }
        />
      </SettingsSection>
    </div>
  );
}

export default function DiagnosisCard({ diagnosis, onAction, busy }: DiagnosisCardProps) {
  if (diagnosis.status === "ok") return null;

  if (diagnosis.status === "waiting") {
    return (
      <VideoScreen
        data-testid="connection-card"
        data-status={diagnosis.status}
        data-question={diagnosis.question}
      >
        <ScreenStatus text={diagnosis.title}>
          <div className="flex items-center gap-x-1" aria-hidden="true">
            {questionNames()
              .slice(FIRST_TIMED_QUESTION - 1)
              .map((name, index) => {
                const question = index + FIRST_TIMED_QUESTION;
                return (
                  <span
                    key={name}
                    className={cx(
                      "h-0.5 w-5 rounded-full transition-colors duration-500",
                      question < diagnosis.question && "bg-accent",
                      question === diagnosis.question && "animate-pulse bg-accent/60",
                      question > diagnosis.question && "bg-line-strong",
                    )}
                  />
                );
              })}
          </div>
        </ScreenStatus>
      </VideoScreen>
    );
  }

  return (
    <VideoScreen
      data-testid="connection-card"
      data-status={diagnosis.status}
      data-question={diagnosis.question}
    >
      <div className="grid w-full max-w-3xl gap-8 md:grid-cols-[minmax(0,1fr)_12rem]">
        <div className="md:self-center">
          <Body diagnosis={diagnosis} onAction={onAction} busy={busy} />
        </div>
        <div className="flex flex-col justify-center border-t border-line pt-6 md:self-stretch md:border-t-0 md:border-l md:pt-0 md:pl-8">
          <Checks diagnosis={diagnosis} />
        </div>
      </div>
    </VideoScreen>
  );
}
