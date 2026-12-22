import { ArrowSquareOutIcon } from "@phosphor-icons/react/ArrowSquareOut";
import { LockKeyholeMinimalisticIcon } from "@solar-icons/react/bold/lock-keyhole-minimalistic";
import { GlobalIcon } from "@solar-icons/react/linear/global";

import { Button, LinkButton } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { TailscaleIcon } from "@components/Icons";
import { SettingsItem } from "@components/SettingsItem";
import type { TailscaleStatus } from "@hooks/stores";
import { m } from "@localizations/messages.js";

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

export const defaultControlURL = "https://controlplane.tailscale.com";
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

export function formatRetryAfter(retryAfter: string) {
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
  const tailscaleSettings = (text: string) => (
    <Button size="SM" theme="light" text={text} onClick={actions.onTailscaleSettings} />
  );

  switch (facts.tailnet) {
    case "off":
      return (
        <SettingsItem
          status="attention"
          title={m.access_tls_tailscale_off()}
          action={tailscaleSettings(m.access_tls_tailscale_set_up())}
        />
      );
    case "needsLogin":
      return (
        <SettingsItem
          status="attention"
          title={m.access_tls_tailscale_needs_login()}
          action={tailscaleSettings(m.access_tls_tailscale_settings())}
        />
      );
    case "needsApproval":
      return (
        <SettingsItem
          status="attention"
          title={m.access_tls_tailscale_needs_approval()}
          action={tailscaleSettings(m.access_tls_tailscale_settings())}
        />
      );
    case "connecting":
      return <SettingsItem loading title={m.access_tls_tailscale_connecting()} />;
    case "noCerts":
      return <SettingsItem title={m.access_tls_tailscale_no_certs()} />;
    case "certsOff":
      return (
        <SettingsItem
          status="attention"
          title={m.access_tls_tailscale_certs_off()}
          action={
            <LinkButton
              size="SM"
              theme="light"
              text={m.access_tls_tailscale_turn_on_in_tailscale()}
              TrailingIcon={ArrowSquareOutIcon}
              to={tailnetAdminDNS}
              target="_blank"
            />
          }
        />
      );
  }

  switch (facts.cert) {
    case "getting":
      return <SettingsItem loading title={m.access_tls_tailscale_getting({ name: facts.name })} />;
    case "failed":
      return (
        <SettingsItem
          status="error"
          title={m.access_tls_tailscale_failed()}
          description={
            facts.retryAfter
              ? m.access_tls_tailscale_rate_limited({ time: formatRetryAfter(facts.retryAfter) })
              : m.access_tls_tailscale_unreachable()
          }
          action={
            <Button
              size="SM"
              theme="light"
              text={m.access_tls_tailscale_try_again()}
              onClick={actions.onRetry}
            />
          }
        />
      );
    case "on":
      return (
        <SettingsItem
          status="ok"
          title={m.access_tls_tailscale_trusted({ name: facts.name })}
          action={
            !facts.openedOnName && (
              <LinkButton
                size="SM"
                theme="light"
                text={m.access_tls_tailscale_open()}
                TrailingIcon={ArrowSquareOutIcon}
                to={`https://${facts.name}`}
                target="_blank"
              />
            )
          }
        />
      );
    case "off":
      return (
        <SettingsItem
          title={facts.name}
          action={
            <Button
              size="SM"
              theme="primary"
              text={m.access_tls_tailscale_turn_on()}
              onClick={actions.onTurnOn}
            />
          }
        />
      );
  }
}

export function TailnetNameScope({ name }: { name: string }) {
  return (
    <div className="divide-y divide-line well text-[13px] leading-5">
      <div className="flex items-center gap-x-2.5 px-3 py-2.5">
        <TailscaleIcon className="size-4" />
        <span className="font-mono text-xs break-all text-ink">{name}</span>
      </div>
      <ul className="space-y-1.5 px-3 py-2.5">
        <li className="flex items-start gap-x-2.5 text-ink">
          <LockKeyholeMinimalisticIcon className="mt-0.5 size-4 shrink-0 text-accent-ink" />
          {m.access_tls_tailscale_dialog_private()}
        </li>
        <li className="flex items-start gap-x-2.5 text-ink-subtle">
          <GlobalIcon className="mt-0.5 size-4 shrink-0" />
          {m.access_tls_tailscale_dialog_public()}
        </li>
      </ul>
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
      wide
      title={m.access_tls_tailscale_dialog_title()}
      description={m.access_tls_tailscale_dialog_description()}
      confirmText={m.access_tls_tailscale_turn_on()}
      onConfirm={onConfirm}
    >
      <TailnetNameScope name={name} />
    </ConfirmDialog>
  );
}
