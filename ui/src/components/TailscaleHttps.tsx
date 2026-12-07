import { LuExternalLink } from "react-icons/lu";

import { Button, LinkButton } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import LoadingSpinner from "@components/LoadingSpinner";
import type { TailscaleStatus } from "@hooks/stores";
import { m } from "@localizations/messages.js";
import { cx } from "@/cva.config";

export type TailnetState =
  | "off"
  | "needsLogin"
  | "needsApproval"
  | "connecting"
  | "certsOff"
  | "noCerts"
  | "ready";
export type CertState = "off" | "getting" | "on" | "failed";

export interface TailscaleCertState {
  state: "getting" | "on" | "failed";
  domain: string;
  retryAfter?: string;
  error?: string;
}

export interface TailscaleHttpsFacts {
  tailnet: TailnetState;
  cert: CertState;
  name: string;
  retryAfter?: string;
  openedOnName: boolean;
}

export interface TailscaleHttpsActions {
  onTurnOn: () => void;
  onRetry: () => void;
  onTailscaleSettings: () => void;
}

const defaultControlURL = "https://controlplane.tailscale.com";
const tailnetAdminDNS = "https://login.tailscale.com/admin/dns";

export function tailnetState(status: TailscaleStatus | null): TailnetState {
  if (!status?.builtin || !status.enabled) return "off";
  if (status.backendState === "NeedsLogin") return "needsLogin";
  if (status.backendState === "NeedsMachineAuth") return "needsApproval";
  if (!status.running) return "connecting";
  if (status.certDomains?.length) return "ready";
  return status.controlURL === defaultControlURL ? "certsOff" : "noCerts";
}

export function tailnetName(status: TailscaleStatus | null) {
  return status?.certDomains?.[0] ?? status?.self?.dnsName?.replace(/\.$/, "") ?? "";
}

export function certState(cert: TailscaleCertState | undefined): CertState {
  return cert?.state ?? "off";
}

type Tone = "ok" | "attention" | "error" | "plain";

const toneClass: Record<Tone, string> = {
  ok: "text-green-700 dark:text-green-400",
  attention: "text-amber-700 dark:text-amber-400",
  error: "text-red-600 dark:text-red-400",
  plain: "text-slate-700 dark:text-slate-300",
};

function Status({ tone, text, spinner }: { tone: Tone; text: string; spinner?: boolean }) {
  return (
    <span className={cx("flex items-center gap-x-1.5 text-sm font-medium", toneClass[tone])}>
      {spinner && <LoadingSpinner className="size-3.5" />}
      {text}
    </span>
  );
}

function Row({ children }: { children: React.ReactNode }) {
  return <div className="flex min-h-7 flex-wrap items-center gap-x-3 gap-y-1">{children}</div>;
}

function formatRetryAfter(retryAfter: string) {
  return new Date(retryAfter).toLocaleString(undefined, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

export function TailscaleHttpsState({
  facts,
  actions,
}: {
  facts: TailscaleHttpsFacts;
  actions: TailscaleHttpsActions;
}) {
  switch (facts.tailnet) {
    case "off":
      return (
        <Row>
          <Status tone="attention" text={m.access_tls_tailscale_off()} />
          <Button
            size="XS"
            theme="light"
            text={m.access_tls_tailscale_set_up()}
            onClick={actions.onTailscaleSettings}
          />
        </Row>
      );
    case "needsLogin":
    case "needsApproval":
      return (
        <Row>
          <Status
            tone="attention"
            text={
              facts.tailnet === "needsLogin"
                ? m.access_tls_tailscale_needs_login()
                : m.access_tls_tailscale_needs_approval()
            }
          />
          <Button
            size="XS"
            theme="light"
            text={m.access_tls_tailscale_settings()}
            onClick={actions.onTailscaleSettings}
          />
        </Row>
      );
    case "connecting":
      return (
        <Row>
          <Status tone="plain" spinner text={m.access_tls_tailscale_connecting()} />
        </Row>
      );
    case "noCerts":
      return (
        <Row>
          <Status tone="plain" text={m.access_tls_tailscale_no_certs()} />
        </Row>
      );
    case "certsOff":
      return (
        <Row>
          <Status tone="attention" text={m.access_tls_tailscale_certs_off()} />
          <LinkButton
            size="XS"
            theme="light"
            text={m.access_tls_tailscale_turn_on_in_tailscale()}
            TrailingIcon={LuExternalLink}
            to={tailnetAdminDNS}
            target="_blank"
          />
        </Row>
      );
  }

  switch (facts.cert) {
    case "getting":
      return (
        <Row>
          <Status
            tone="plain"
            spinner
            text={m.access_tls_tailscale_getting({ name: facts.name })}
          />
        </Row>
      );
    case "failed":
      return (
        <div className="space-y-1">
          <Row>
            <Status tone="error" text={m.access_tls_tailscale_failed()} />
            <Button
              size="XS"
              theme="light"
              text={m.access_tls_tailscale_try_again()}
              onClick={actions.onRetry}
            />
          </Row>
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {facts.retryAfter
              ? m.access_tls_tailscale_rate_limited({
                  time: formatRetryAfter(facts.retryAfter),
                })
              : m.access_tls_tailscale_unreachable()}
          </p>
        </div>
      );
    case "on":
      return (
        <Row>
          <Status tone="ok" text={m.access_tls_tailscale_trusted({ name: facts.name })} />
          {!facts.openedOnName && (
            <LinkButton
              size="XS"
              theme="light"
              text={m.access_tls_tailscale_open()}
              TrailingIcon={LuExternalLink}
              to={`https://${facts.name}`}
              target="_blank"
            />
          )}
        </Row>
      );
    case "off":
      return (
        <Button
          size="SM"
          theme="primary"
          text={m.access_tls_tailscale_turn_on()}
          onClick={actions.onTurnOn}
        />
      );
  }
}

function PublicLogEntry({ name }: { name: string }) {
  const today = new Date().toLocaleDateString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
  });
  return (
    <div className="overflow-hidden rounded-md border border-slate-800/15 text-sm dark:border-slate-300/20">
      <div className="bg-slate-100 px-3 py-1 text-xs font-medium text-slate-600 dark:bg-slate-800 dark:text-slate-400">
        {m.access_tls_tailscale_public_log()}
      </div>
      <div className="space-y-0.5 px-3 py-2">
        <div className="font-mono text-xs break-all text-slate-950 dark:text-white">{name}</div>
        <div className="text-xs text-slate-500 dark:text-slate-400">Let's Encrypt · {today}</div>
      </div>
    </div>
  );
}

export function TailscaleHttpsDialog({
  open,
  name,
  onClose,
  onConfirm,
}: {
  open: boolean;
  name: string;
  onClose: () => void;
  onConfirm: () => void;
}) {
  return (
    <ConfirmDialog
      open={open}
      onClose={onClose}
      variant="info"
      title={m.access_tls_tailscale_dialog_title()}
      description={m.access_tls_tailscale_dialog_description()}
      confirmText={m.access_tls_tailscale_turn_on()}
      onConfirm={onConfirm}
    >
      <div className="space-y-2">
        <PublicLogEntry name={name} />
        <p className="text-sm text-slate-700 dark:text-slate-300">
          {m.access_tls_tailscale_dialog_scope()}
        </p>
      </div>
    </ConfirmDialog>
  );
}
