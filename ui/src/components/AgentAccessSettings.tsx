import { ArrowUpRightIcon } from "@phosphor-icons/react/ArrowUpRight";
import { CheckIcon } from "@phosphor-icons/react/Check";
import { CheckCircleIcon } from "@phosphor-icons/react/CheckCircle";
import { CopyIcon } from "@phosphor-icons/react/Copy";
import { CursorClickIcon } from "@phosphor-icons/react/CursorClick";
import { EyeIcon } from "@phosphor-icons/react/Eye";
import { InfoIcon } from "@phosphor-icons/react/Info";
import { KeyIcon } from "@phosphor-icons/react/Key";
import { PlusIcon } from "@phosphor-icons/react/Plus";
import { ShieldCheckIcon } from "@phosphor-icons/react/ShieldCheck";
import { XIcon } from "@phosphor-icons/react/X";
import { useRef, useState } from "react";

import { cx } from "@/cva.config";
import { Button } from "@components/Button";
import Card, { optionTile } from "@components/Card";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { SiClaude, SiOpenai, SiTailscale } from "@components/Icons";
import { InputFieldWithLabel } from "@components/InputField";
import LoadingSpinner from "@components/LoadingSpinner";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import { useCopyToClipboard } from "@components/useCopyToClipBoard";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { m } from "@localizations/messages.js";

export type AgentRole = "view" | "control" | "admin";
export type AgentClientId = "claude-code" | "codex" | "other" | "api";

export interface AgentAddress {
  network: "local" | "tailscale";
  url: string;
}

export interface AgentToken {
  id: string;
  name: string;
  role: AgentRole;
  client: AgentClientId;
  lastUsedAt: Date | null;
  expiresAt: Date | null;
}

interface AgentAccessSettingsProps {
  readonly enabled: boolean;
  readonly tokens: AgentToken[];
  readonly addresses: AgentAddress[];
  readonly defaultAddress: string;
  readonly hostname?: string;
  readonly throughCloud: boolean;
  readonly onEnabledChange: (enabled: boolean) => void;
  readonly onCreate: (
    name: string,
    role: AgentRole,
    client: AgentClientId,
    expiresInDays: number | null,
  ) => Promise<{ id: string; secret: string } | null>;
  readonly onRevoke: (id: string) => void;
}

type IconType = React.FC<{ className?: string; style?: React.CSSProperties }>;

const McpIcon: IconType = props => (
  <svg viewBox="0 0 24 24" fill="currentColor" {...props}>
    <path d="M13.85 0a4.16 4.16 0 0 0-2.95 1.217L1.456 10.66a.835.835 0 0 0 0 1.18.835.835 0 0 0 1.18 0l9.442-9.442a2.49 2.49 0 0 1 3.541 0 2.49 2.49 0 0 1 0 3.541L8.59 12.97l-.1.1a.835.835 0 0 0 0 1.18.835.835 0 0 0 1.18 0l.1-.098 7.03-7.034a2.49 2.49 0 0 1 3.542 0l.049.05a2.49 2.49 0 0 1 0 3.54l-8.54 8.54a1.96 1.96 0 0 0 0 2.755l1.753 1.753a.835.835 0 0 0 1.18 0 .835.835 0 0 0 0-1.18l-1.753-1.753a.266.266 0 0 1 0-.394l8.54-8.54a4.185 4.185 0 0 0 0-5.9l-.05-.05a4.16 4.16 0 0 0-2.95-1.218c-.2 0-.401.02-.6.048a4.17 4.17 0 0 0-1.17-3.552A4.16 4.16 0 0 0 13.85 0m0 3.333a.84.84 0 0 0-.59.245L6.275 10.56a4.186 4.186 0 0 0 0 5.902 4.186 4.186 0 0 0 5.902 0L19.16 9.48a.835.835 0 0 0 0-1.18.835.835 0 0 0-1.18 0l-6.985 6.984a2.49 2.49 0 0 1-3.54 0 2.49 2.49 0 0 1 0-3.54l6.983-6.985a.835.835 0 0 0 0-1.18.84.84 0 0 0-.59-.245" />
  </svg>
);

interface ConnectField {
  label?: string;
  text: string;
}

interface AgentClient {
  id: AgentClientId;
  name: string;
  Icon: IconType;
  color?: string;
  instruction: string;
  status?: { waiting: string; connected: string };
  fields: (deviceUrl: string, secret: string, serverName: string) => ConnectField[];
  note?: { text: string; linkText: string; href: string };
}

const agentClients: (AgentClient & { maker: string; defaultName: string })[] = [
  {
    id: "claude-code",
    name: "Claude Code",
    maker: "Anthropic",
    Icon: SiClaude,
    color: "#D97757",
    defaultName: "claude-code",
    status: {
      waiting: "Waiting for Claude Code to connect",
      connected: "Claude Code is connected",
    },
    instruction: "Run this command in your terminal.",
    fields: (deviceUrl, secret, serverName) => [
      {
        text: `claude mcp add --transport http ${serverName} ${deviceUrl}/api/mcp --header "Authorization: Bearer ${secret}"`,
      },
    ],
  },
  {
    id: "codex",
    name: "Codex",
    maker: "OpenAI",
    Icon: SiOpenai,
    defaultName: "codex",
    status: {
      waiting: "Waiting for Codex to connect",
      connected: "Codex is connected",
    },
    instruction: "Run these commands in your terminal.",
    fields: (deviceUrl, secret, serverName) => {
      const variable = `JETKVM_TOKEN_${serverName.replace(/-/g, "_").toUpperCase()}`;
      return [
        {
          text: `export ${variable}=${secret}\ncodex mcp add ${serverName} --url ${deviceUrl}/api/mcp --bearer-token-env-var ${variable}`,
        },
      ];
    },
  },
  {
    id: "other",
    name: "Other",
    maker: "Any MCP client",
    Icon: McpIcon,
    defaultName: "agent",
    status: {
      waiting: "Waiting for the agent to connect",
      connected: "The agent is connected",
    },
    instruction: "Add an HTTP MCP server to your client with these two values.",
    fields: (deviceUrl, secret) => [
      { label: "Server URL", text: `${deviceUrl}/api/mcp` },
      { label: "Header", text: `Authorization: Bearer ${secret}` },
    ],
  },
];

const apiClient: AgentClient = {
  id: "api",
  name: "API token",
  Icon: KeyIcon,
  instruction: "Send the token with each call. Run this example in your terminal.",
  fields: (deviceUrl, secret) => [
    {
      text: `export JETKVM_TOKEN=${secret}\ncurl ${deviceUrl}/api/rpc \\\n  -H "Authorization: Bearer $JETKVM_TOKEN" \\\n  -d '{"jsonrpc":"2.0","id":1,"method":"getDeviceID"}'`,
    },
  ],
  note: {
    text: "The example reads the device ID. You can call every method that the web UI uses.",
    linkText: "API reference",
    href: "https://github.com/jetkvm/kvm/blob/dev/API.md",
  },
};

const clientById = (id: AgentClientId) =>
  agentClients.find(client => client.id === id) ?? apiClient;

const tailscaleDocsUrl = "https://jetkvm.com/docs/networking/tailscale";

function hostOf(url: string) {
  return url.replace(/^https?:\/\//, "");
}

function networkLabel(address: AgentAddress) {
  const host = hostOf(address.url);
  if (address.network === "tailscale") return "Tailscale";
  if (host.endsWith(".local")) return "Local name";
  if (/^[\d.]+$/.test(host) || host.startsWith("[")) return "IP address";
  return host;
}

function addressLabels(addresses: AgentAddress[]) {
  const labels = addresses.map(networkLabel);
  return labels.map((label, index) =>
    labels.indexOf(label) === labels.lastIndexOf(label) ? label : hostOf(addresses[index].url),
  );
}

const capabilities = [
  "See the screen",
  "Type and click",
  "Power on, off and reset",
  "Mount disk images",
  "Change JetKVM settings",
  "Update or reset the JetKVM",
];

const roles: {
  value: AgentRole;
  title: string;
  Icon: IconType;
  recommended?: boolean;
  effect: string;
  allowed: number;
}[] = [
  {
    value: "view",
    title: "View",
    Icon: EyeIcon,
    effect: "It watches the computer.",
    allowed: 1,
  },
  {
    value: "control",
    title: "Control",
    Icon: CursorClickIcon,
    recommended: true,
    effect: "It works on the computer like a person at the desk.",
    allowed: 4,
  },
  {
    value: "admin",
    title: "Admin",
    Icon: ShieldCheckIcon,
    effect: "It works on the computer and manages this JetKVM.",
    allowed: 6,
  },
];

const roleBadge: Record<AgentRole, string> = {
  view: "bg-surface-strong text-ink-muted",
  control: "bg-blue-700/10 text-blue-700 dark:bg-blue-400/15 dark:text-blue-300",
  admin: "bg-red-600/10 text-red-700 dark:bg-red-400/15 dark:text-red-300",
};

const expiryOptions = [
  { value: "1", label: "1 day" },
  { value: "7", label: "7 days" },
  { value: "30", label: "30 days" },
  { value: "90", label: "90 days" },
  { value: "never", label: "Never" },
];

function expiry(date: Date | null) {
  if (!date) return null;
  const remaining = date.getTime() - Date.now();
  if (remaining <= 0) {
    const days = Math.floor(-remaining / 86400000);
    return {
      expired: true,
      text: days < 1 ? "Expired today" : `Expired ${days} d ago`,
    };
  }
  const hours = Math.ceil(remaining / 3600000);
  return {
    expired: false,
    text: hours < 24 ? `Expires in ${hours} h` : `Expires in ${Math.round(hours / 24)} d`,
  };
}

function lastUsed(date: Date | null) {
  if (!date) return "Never used";
  const minutes = Math.round((Date.now() - date.getTime()) / 60000);
  if (minutes < 1) return "Active just now";
  if (minutes < 60) return `Active ${minutes} min ago`;
  const hours = Math.round(minutes / 60);
  if (hours < 24) return `Active ${hours} h ago`;
  return `Active ${Math.round(hours / 24)} d ago`;
}

function ClientLogo({ client }: { client: AgentClient }) {
  return (
    <span className="block shrink-0 rounded-lg bg-column p-2">
      <client.Icon
        className="h-5 w-5 text-ink"
        style={client.color ? { color: client.color } : undefined}
      />
    </span>
  );
}

function Snippet({ label, text, tabs }: ConnectField & { tabs?: React.ReactNode }) {
  const { copy, isCopied } = useCopyToClipboard();
  const copyButton = (
    <div className={cx("shrink-0", !tabs && "absolute top-1.5 right-1.5")}>
      <Button
        size="XS"
        theme={tabs ? "blank" : "light"}
        LeadingIcon={isCopied ? CheckIcon : CopyIcon}
        text={isCopied ? m.copied() : m.copy()}
        onClick={() => void copy(text)}
      />
    </div>
  );
  return (
    <div className="space-y-1">
      {label && <div className="text-xs font-medium text-ink-muted select-none">{label}</div>}
      <div className="overflow-hidden rounded-lg bg-surface">
        {tabs && (
          <div className="flex items-center justify-between gap-x-3 border-b border-line py-1 pr-1 pl-1.5">
            {tabs}
            {copyButton}
          </div>
        )}
        <div className="relative">
          <pre
            className={cx(
              "p-3 font-mono text-xs leading-relaxed text-ink",
              !tabs && "pr-24",
              label
                ? "overflow-x-auto whitespace-nowrap [scrollbar-width:none]"
                : "wrap-anywhere whitespace-pre-wrap",
            )}
          >
            {text}
          </pre>
          {!tabs && copyButton}
        </div>
      </div>
    </div>
  );
}

function Step({
  number,
  title,
  status,
  summary,
  last,
  onReopen,
  actions,
  children,
}: {
  number: number;
  title: string;
  status: "done" | "current" | "upcoming";
  summary?: React.ReactNode;
  last?: boolean;
  onReopen?: () => void;
  actions?: React.ReactNode;
  children?: React.ReactNode;
}) {
  const reopenable = status === "done" && onReopen !== undefined;
  return (
    <div className="flex gap-x-3">
      <div className="flex flex-col items-center">
        <div
          className={cx(
            "flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold transition-colors duration-300 select-none",
            status === "done" && "bg-accent text-white",
            status === "current" && "bg-accent text-white ring-4 ring-accent/15",
            status === "upcoming" && "bg-surface-strong text-ink-subtle",
          )}
        >
          {status === "done" ? <CheckIcon weight="bold" className="h-3.5 w-3.5" /> : number}
        </div>
        {!last && <div className="mt-1 w-px grow bg-line-strong" />}
      </div>
      <div className={cx("min-w-0 grow", last ? "pb-0" : status === "current" ? "pb-6" : "pb-4")}>
        <button
          type="button"
          disabled={!reopenable}
          onClick={onReopen}
          className={cx(
            "group -mx-2 -my-1 flex min-h-8 w-[calc(100%+1rem)] items-center justify-between gap-x-3 rounded-md px-2 py-1 text-left transition-colors select-none",
            reopenable && "cursor-pointer hover:bg-surface",
          )}
        >
          <span
            className={cx(
              "text-sm font-semibold",
              status === "upcoming" ? "text-ink-subtle" : "text-ink",
            )}
          >
            {title}
          </span>
          {status === "done" && (
            <span className="flex min-w-0 items-center gap-x-2 text-sm text-ink-muted">
              <span className="flex min-w-0 items-center gap-x-1.5 truncate">{summary}</span>
              {reopenable && (
                <span className="shrink-0 text-xs font-medium text-accent-ink">Edit</span>
              )}
            </span>
          )}
        </button>
        {status === "current" && (
          <div className="mt-3">
            {children}
            {actions && <div className="mt-4 flex items-center gap-x-2">{actions}</div>}
          </div>
        )}
      </div>
    </div>
  );
}

function Radio({ checked }: { checked: boolean }) {
  return (
    <span
      className={cx(
        "flex h-4 w-4 shrink-0 items-center justify-center rounded-full border transition-colors",
        checked ? "border-accent bg-accent" : "border-ink-faint",
      )}
    >
      {checked && <span className="h-1.5 w-1.5 rounded-full bg-white" />}
    </span>
  );
}

const optionCard = "relative flex flex-col items-start p-4 text-left";

interface Connection {
  id: string;
  secret: string;
}

type ConnectKind = "agent" | "api";

function ConnectFlow({
  kind,
  tokens,
  addresses,
  defaultAddress,
  hostname,
  throughCloud,
  onCreate,
  onClose,
}: Pick<
  AgentAccessSettingsProps,
  "tokens" | "addresses" | "defaultAddress" | "hostname" | "throughCloud" | "onCreate"
> & {
  kind: ConnectKind;
  onClose: () => void;
}) {
  const first = kind === "api" ? 2 : 1;
  const [step, setStep] = useState(first);
  const [client, setClient] = useState<AgentClient | null>(kind === "api" ? apiClient : null);
  const [role, setRole] = useState<AgentRole | null>(null);
  const [name, setName] = useState("");
  const [connection, setConnection] = useState<Connection | null>(null);
  const [expires, setExpires] = useState(kind === "api" ? "never" : "30");
  const [url, setUrl] = useState<string | null>(null);
  const selectedHost = hostOf(url ?? defaultAddress);
  const address = addresses.find(option => hostOf(option.url) === selectedHost) ?? addresses[0];
  const serverName = hostname?.replace(/[^\w-]+/g, "-").replace(/^-+|-+$/g, "") || "jetkvm";
  const localOnlyThroughCloud =
    throughCloud && addresses.every(option => option.network === "local");

  const selectedRole = roles.find(option => option.value === role);
  const connected = tokens.find(token => token.id === connection?.id)?.lastUsedAt != null;
  const statusOf = (number: number) =>
    step === number ? "current" : step > number ? "done" : "upcoming";

  const [creating, setCreating] = useState(false);
  const createStarted = useRef(false);
  const reopen = (number: number) => (connection || creating ? undefined : () => setStep(number));
  const create = async () => {
    const tokenName = name.trim();
    if (!client || !role || !tokenName || createStarted.current) return;
    createStarted.current = true;
    setCreating(true);
    const created = await onCreate(
      tokenName,
      role,
      client.id,
      expires === "never" ? null : Number(expires),
    );
    createStarted.current = false;
    setCreating(false);
    if (!created) return;
    setConnection(created);
    setStep(4);
  };

  const labels = addressLabels(addresses);
  const addressTabs = (
    <div className="flex min-w-0 gap-x-1 overflow-x-auto select-none [scrollbar-width:none]">
      {addresses.map((option, index) => (
        <button
          key={option.url}
          type="button"
          onClick={() => setUrl(option.url)}
          title={hostOf(option.url)}
          className={cx(
            "flex h-7 shrink-0 items-center gap-x-1.5 rounded-md px-2.5 text-xs font-medium transition-colors",
            address.url === option.url
              ? "bg-control text-ink shadow-xs"
              : "text-ink-subtle hover:bg-surface-strong hover:text-ink",
          )}
        >
          {option.network === "tailscale" && <SiTailscale className="h-3 w-3 shrink-0" />}
          {labels[index]}
        </button>
      ))}
      {addresses.every(option => option.network !== "tailscale") && (
        <a
          href={tailscaleDocsUrl}
          target="_blank"
          rel="noopener noreferrer"
          title="Set up Tailscale to connect from any network"
          className="flex h-7 shrink-0 items-center gap-x-1.5 rounded-md px-2.5 text-xs font-medium text-ink-subtle transition-colors hover:bg-surface-strong hover:text-ink"
        >
          <SiTailscale className="h-3 w-3 shrink-0" />
          Tailscale
          <ArrowUpRightIcon className="h-3 w-3 shrink-0" />
        </a>
      )}
    </div>
  );

  const back = step > first && (
    <Button
      size="SM"
      theme="blank"
      text="Back"
      disabled={creating}
      onClick={() => setStep(step - 1)}
    />
  );
  const next = (enabled: boolean) => (
    <Button
      size="SM"
      theme="primary"
      text="Continue"
      disabled={!enabled}
      onClick={() => setStep(step + 1)}
    />
  );

  return (
    <section>
      <div className="mb-5 flex items-center justify-between px-1 select-none">
        <h2 className="text-[15px] leading-6 font-semibold text-ink">
          {kind === "api" ? "Create an API token" : "Connect an agent"}
        </h2>
        <Button
          size="XS"
          theme="blank"
          LeadingIcon={XIcon}
          aria-label={m.close()}
          disabled={creating}
          onClick={onClose}
        />
      </div>

      {kind === "agent" && (
        <Step
          number={1}
          title="Choose your agent"
          status={statusOf(1)}
          onReopen={reopen(1)}
          actions={next(client !== null)}
          summary={
            client && (
              <>
                <client.Icon
                  className="h-3.5 w-3.5 shrink-0"
                  style={client.color ? { color: client.color } : undefined}
                />
                {client.name}
              </>
            )
          }
        >
          <div className="grid gap-3 sm:grid-cols-3">
            {agentClients.map(option => (
              <button
                key={option.id}
                type="button"
                onClick={() => {
                  if (!name.trim() || agentClients.some(other => other.defaultName === name)) {
                    setName(option.defaultName);
                  }
                  setClient(option);
                }}
                className={cx(optionCard, optionTile(client?.id === option.id))}
              >
                <div className="flex w-full items-start justify-between">
                  <Card className="w-auto bg-column">
                    <div className="p-2">
                      <option.Icon
                        className="h-6 w-6 text-ink"
                        style={option.color ? { color: option.color } : undefined}
                      />
                    </div>
                  </Card>
                  <Radio checked={client?.id === option.id} />
                </div>
                <h3 className="mt-3 text-sm font-semibold text-ink">{option.name}</h3>
                <p className="text-xs text-ink-subtle">{option.maker}</p>
              </button>
            ))}
          </div>
        </Step>
      )}

      <Step
        number={3 - first}
        title="Choose what it can do"
        status={statusOf(2)}
        onReopen={reopen(2)}
        actions={
          <>
            {next(role !== null)}
            {back}
          </>
        }
        summary={selectedRole?.title}
      >
        <div className="space-y-2">
          {roles.map(option => (
            <button
              key={option.value}
              type="button"
              onClick={() => setRole(option.value)}
              className={cx(
                optionCard,
                "w-full flex-row gap-x-3",
                optionTile(role === option.value),
              )}
            >
              <Card className="w-auto shrink-0 rounded-md bg-column">
                <div className="p-1">
                  <option.Icon className="h-4 w-4 shrink-0 text-accent-ink" />
                </div>
              </Card>
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-x-2">
                  <h3 className="text-sm font-semibold text-ink">{option.title}</h3>
                  {option.recommended && (
                    <span className="rounded-full bg-blue-700/10 px-2 py-0.5 text-[10px] leading-none font-medium text-blue-700 dark:bg-blue-400/15 dark:text-blue-300">
                      Recommended
                    </span>
                  )}
                </div>
                <p className="mt-0.5 text-xs text-ink-muted">{option.effect}</p>
                <ul className="mt-2 flex flex-wrap gap-x-3 gap-y-1">
                  {capabilities.slice(0, option.allowed).map(capability => (
                    <li key={capability} className="flex items-center gap-x-1 text-xs text-ink">
                      <CheckIcon weight="bold" className="h-3 w-3 shrink-0 text-green-600" />
                      {capability}
                    </li>
                  ))}
                </ul>
              </div>
              <Radio checked={role === option.value} />
            </button>
          ))}
        </div>
      </Step>

      <Step
        number={4 - first}
        title="Name it"
        status={statusOf(3)}
        onReopen={reopen(3)}
        actions={
          <>
            <Button
              size="SM"
              theme="primary"
              text="Create token"
              loading={creating}
              disabled={!name.trim()}
              onClick={() => void create()}
            />
            {back}
          </>
        }
        summary={
          <>
            <span className="font-mono text-xs">{name}</span>
            <span className="text-ink-subtle">
              ·{" "}
              {expires === "never"
                ? "No expiry"
                : expiryOptions.find(o => o.value === expires)?.label}
            </span>
          </>
        }
      >
        <div className="space-y-2">
          <div className="flex max-w-md items-end gap-x-3">
            <div className="grow">
              <InputFieldWithLabel
                label="Name"
                size="SM"
                autoFocus
                placeholder={kind === "api" ? "backup-script" : undefined}
                value={name}
                disabled={creating}
                onChange={e => setName(e.target.value)}
                onKeyDown={e => e.key === "Enter" && void create()}
              />
            </div>
            <Select
              size="SM"
              label="Expires"
              value={expires}
              disabled={creating}
              options={expiryOptions}
              onChange={next => setExpires(next)}
            />
          </div>
          <div className="text-xs text-ink-muted">
            The name shows on the screen while the token is in use.
          </div>
        </div>
      </Step>

      <Step
        number={5 - first}
        title={kind === "api" ? "Use it" : "Connect"}
        status={statusOf(4)}
        last
        actions={
          <Button
            size="SM"
            theme={connected || !client?.status ? "primary" : "light"}
            text="Done"
            onClick={onClose}
          />
        }
      >
        {client && connection && (
          <div className="space-y-3">
            <div className="text-xs text-ink-muted">
              {client.instruction} The token shows only now.
            </div>
            {localOnlyThroughCloud && (
              <div className="flex items-start gap-x-2.5 rounded-lg bg-surface px-3 py-2.5">
                <InfoIcon className="mt-0.5 h-4 w-4 shrink-0 text-accent-ink" />
                <div className="min-w-0">
                  <div className="text-[13px] leading-5 font-semibold text-ink">
                    Local network only
                  </div>
                  <div className="text-xs text-ink-muted">
                    Run this on a computer in the same network as the JetKVM.
                  </div>
                </div>
              </div>
            )}
            {client.fields(address.url, connection.secret, serverName).map((field, index) => (
              <Snippet
                key={field.label ?? index}
                {...field}
                tabs={index === 0 ? addressTabs : undefined}
              />
            ))}
            {client.note && (
              <p className="text-xs text-ink-subtle">
                {client.note.text}{" "}
                <a
                  href={client.note.href}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-x-0.5 font-medium text-accent-ink hover:underline"
                >
                  {client.note.linkText}
                  <ArrowUpRightIcon className="h-3 w-3" />
                </a>
              </p>
            )}
            {client.status &&
              (connected ? (
                <div className="flex items-center gap-x-2 text-[13px] font-medium text-green-700 dark:text-green-400">
                  <CheckCircleIcon weight="fill" className="h-4 w-4" />
                  {client.status.connected}
                </div>
              ) : (
                <div className="flex items-center gap-x-2 text-[13px] text-ink-muted">
                  <LoadingSpinner className="h-4 w-4 text-accent" />
                  {client.status.waiting}
                </div>
              ))}
          </div>
        )}
      </Step>
    </section>
  );
}

export default function AgentAccessSettings({
  enabled,
  tokens,
  addresses,
  defaultAddress,
  hostname,
  throughCloud,
  onEnabledChange,
  onCreate,
  onRevoke,
}: AgentAccessSettingsProps) {
  const isPhone = usePhoneLayout();
  const [connecting, setConnecting] = useState<ConnectKind | null>(null);
  const [revoking, setRevoking] = useState<AgentToken | null>(null);
  const [revokeOpen, setRevokeOpen] = useState(false);
  const [connectedToken, setConnectedToken] = useState<string | null>(null);

  const connect = (kind: ConnectKind | null) => {
    setConnecting(kind);
    setConnectedToken(null);
  };
  const revoke = (id: string) => {
    onRevoke(id);
    if (id === connectedToken) connect(null);
  };

  return (
    <>
      <SettingsPageHeader
        title="Agents and API"
        description="Let an AI agent or your own code see and operate the connected computer."
      />

      <SettingsSection>
        <SettingsItem
          title="Allow agents and API access"
          description="Over MCP or the HTTP API, with a token."
        >
          <Switch
            checked={enabled}
            onChange={e => {
              connect(null);
              onEnabledChange(e.target.checked);
            }}
          />
        </SettingsItem>
      </SettingsSection>

      {enabled && tokens.length === 0 && !connecting && (
        <SettingsSection>
          <div className="flex flex-col items-center px-6! py-10! text-center">
            <div className="flex justify-center gap-x-2">
              {agentClients.map(client => (
                <ClientLogo key={client.id} client={client} />
              ))}
            </div>
            <h2 className="mt-4 text-sm font-semibold text-ink">Nothing connected yet</h2>
            <p className="mt-1 text-[13px] text-ink-subtle">
              Connect an AI agent, or create a token for your own code.
            </p>
            <div className="mt-5 flex flex-wrap justify-center gap-2">
              <Button
                size="SM"
                theme="primary"
                text="Connect an agent"
                onClick={() => connect("agent")}
              />
              <Button
                size="SM"
                theme="light"
                text="Create API token"
                onClick={() => connect("api")}
              />
            </div>
          </div>
        </SettingsSection>
      )}

      {enabled && tokens.length > 0 && (
        <SettingsSection>
          {tokens.map(token => (
            <div key={token.id} className="flex items-center justify-between gap-x-4">
              <div className="flex min-w-0 items-center gap-x-3">
                <ClientLogo client={clientById(token.client)} />
                <div className="min-w-0">
                  <div className="flex items-center gap-x-2">
                    <span className="truncate text-sm leading-normal font-semibold text-ink">
                      {token.name}
                    </span>
                    <span
                      className={cx(
                        "shrink-0 rounded-full px-2 py-0.5 text-[10px] leading-none font-medium capitalize",
                        roleBadge[token.role],
                      )}
                    >
                      {token.role}
                    </span>
                  </div>
                  <div className="truncate text-xs leading-normal text-ink-subtle">
                    {clientById(token.client).name} ·{" "}
                    {expiry(token.expiresAt)?.expired ? (
                      <span className="font-medium text-danger-ink">
                        {expiry(token.expiresAt)?.text}
                      </span>
                    ) : (
                      [lastUsed(token.lastUsedAt), expiry(token.expiresAt)?.text]
                        .filter(Boolean)
                        .join(" · ")
                    )}
                  </div>
                </div>
              </div>
              <Button
                size="XS"
                theme="light"
                text={expiry(token.expiresAt)?.expired ? "Remove" : "Revoke"}
                onClick={() => {
                  if (expiry(token.expiresAt)?.expired) {
                    revoke(token.id);
                    return;
                  }
                  setRevoking(token);
                  setRevokeOpen(true);
                }}
              />
            </div>
          ))}
          {!connecting && (
            <div className={cx("flex gap-2", isPhone && "flex-col")}>
              <Button
                size="SM"
                theme="light"
                text="Connect an agent"
                LeadingIcon={PlusIcon}
                fullWidth={isPhone}
                textAlign="center"
                onClick={() => connect("agent")}
              />
              <Button
                size="SM"
                theme="light"
                text="Create API token"
                LeadingIcon={PlusIcon}
                fullWidth={isPhone}
                textAlign="center"
                onClick={() => connect("api")}
              />
            </div>
          )}
        </SettingsSection>
      )}

      {enabled && connecting && (
        <ConnectFlow
          key={connecting}
          kind={connecting}
          tokens={tokens}
          addresses={addresses}
          defaultAddress={defaultAddress}
          hostname={hostname}
          throughCloud={throughCloud}
          onCreate={async (...token) => {
            const created = await onCreate(...token);
            if (created) setConnectedToken(created.id);
            return created;
          }}
          onClose={() => connect(null)}
        />
      )}

      <ConfirmDialog
        open={revokeOpen}
        onClose={() => setRevokeOpen(false)}
        variant="danger"
        title={`Revoke ${revoking?.name ?? ""}?`}
        description="The token stops working at once. You cannot restore a revoked token."
        confirmText="Revoke"
        onConfirm={() => {
          if (revoking) revoke(revoking.id);
          setRevokeOpen(false);
        }}
      />
    </>
  );
}
