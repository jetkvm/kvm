import { ClockIcon } from "@phosphor-icons/react/Clock";
import { UploadSimpleIcon } from "@phosphor-icons/react/UploadSimple";
import { XCircleIcon } from "@phosphor-icons/react/XCircle";
import { useCallback, useEffect, useId, useRef, useState } from "react";

import { cx } from "@/cva.config";
import notifications from "@/notifications";
import { sleep } from "@/utils";
import {
  canReplace,
  clockOffset,
  EXTRA_CA_MAX_CERTS,
  EXTRA_CA_MAX_INPUT_BYTES,
  EXTRA_CA_PATH,
  expiryOf,
  hasExpired,
  inputBytes,
  latestOnly,
  notCaCount,
  showsEditor,
  usableCertificates,
  type ExtraCaCertificate,
  type ExtraCaCheck,
  type ExtraCaError,
  type ExtraCaState,
} from "@/utils/extraCa";
import { Button } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import LoadingSpinner from "@components/LoadingSpinner";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsSection } from "@components/SettingsSection";
import { TextAreaWithLabel } from "@components/TextArea";
import { useFailsafeModeStore } from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";
import { getLocale } from "@localizations/runtime.js";

const REBOOT_REDIRECT_DELAY_MS = 7000;
const RPC_TIMEOUT_MS = 15_000;
const CLOCK_TICK_MS = 30_000;

type Reply = { ok: true; result: unknown } | { ok: false; message: string };
type Op = "idle" | "checking" | "saving" | "removing" | "reboot";

function errorText(resp: JsonRpcResponse) {
  if (!("error" in resp)) return "";
  return typeof resp.error.data === "string" ? resp.error.data : m.unknown_error();
}

function formatDate(iso: string) {
  return iso.slice(0, 10);
}

function days(count: number) {
  return new Intl.NumberFormat(getLocale(), {
    style: "unit",
    unit: "day",
    unitDisplay: "long",
  }).format(count);
}

function checkError(error: ExtraCaError, certificates: ExtraCaCertificate[]) {
  switch (error) {
    case "empty":
      return m.extra_ca_error_empty();
    case "too_large":
      return m.extra_ca_error_too_large({ size: EXTRA_CA_MAX_INPUT_BYTES / 1024 });
    case "too_many":
      return m.extra_ca_error_too_many({ max: EXTRA_CA_MAX_CERTS });
    case "malformed":
      return m.extra_ca_error_malformed();
    case "other_block":
      return m.extra_ca_error_other_block();
    case "duplicate":
      return m.extra_ca_error_duplicate();
    case "builtin":
      return m.extra_ca_error_builtin();
    case "not_ca":
      return certificates.length === 1
        ? m.extra_ca_error_not_ca_one()
        : m.extra_ca_error_not_ca_some({
            count: notCaCount(certificates),
            total: certificates.length,
          });
    default:
      return m.extra_ca_error_invalid();
  }
}

function unusableText(reason: ExtraCaState["reason"]) {
  switch (reason) {
    case "not_regular":
      return m.extra_ca_unusable_not_regular();
    case "too_large":
      return m.extra_ca_unusable_too_large();
    case "unreadable":
      return m.extra_ca_unusable_unreadable();
    default:
      return m.extra_ca_unusable_no_usable();
  }
}

function problemText(problem: ExtraCaCertificate["problem"]) {
  switch (problem) {
    case "duplicate":
      return m.extra_ca_problem_duplicate();
    case "builtin":
      return m.extra_ca_problem_builtin();
    default:
      return m.extra_ca_problem_not_ca();
  }
}

function Notice({
  tone,
  lead,
  detail,
  testId,
}: {
  tone: "bad" | "warn";
  lead: string;
  detail: string;
  testId: string;
}) {
  const Icon = tone === "bad" ? XCircleIcon : ClockIcon;
  return (
    <p
      role={tone === "bad" ? "alert" : "status"}
      data-testid={testId}
      className={cx(
        "mb-2.5 flex items-start gap-2 rounded-lg px-2.5 py-2 text-[12.5px] leading-[18px]",
        tone === "bad"
          ? "bg-red-600 text-white"
          : "bg-yellow-500/15 text-yellow-800 dark:bg-yellow-400/15 dark:text-yellow-200",
      )}
    >
      <Icon
        className="mt-px size-4 shrink-0"
        weight={tone === "bad" ? "bold" : "regular"}
        aria-hidden
      />
      <span>
        <b className="font-semibold">{lead}</b> {detail}
      </span>
    </p>
  );
}

function ExpiryMessage({ cert, now }: { cert: ExtraCaCertificate; now: number }) {
  const expiry = expiryOf(cert, now);
  switch (expiry.kind) {
    case "expired":
      return (
        <Notice
          tone="bad"
          testId="extra-ca-expired"
          lead={
            expiry.days === 0
              ? m.extra_ca_expired_today()
              : m.extra_ca_expired_ago({ duration: days(expiry.days) })
          }
          detail={m.extra_ca_expired_detail()}
        />
      );
    case "soon":
      return (
        <Notice
          tone="warn"
          testId="extra-ca-expiring"
          lead={m.extra_ca_expiring_left({ duration: days(expiry.days) })}
          detail={m.extra_ca_expiring_detail({ date: formatDate(cert.notAfter) })}
        />
      );
    case "future":
      return (
        <Notice
          tone="warn"
          testId="extra-ca-not-yet"
          lead={m.extra_ca_not_yet_lead({ date: formatDate(expiry.from) })}
          detail={m.extra_ca_not_yet_detail()}
        />
      );
    default:
      return null;
  }
}

function Pill({
  tone,
  children,
}: {
  tone: "ok" | "warn" | "bad" | "neutral";
  children: React.ReactNode;
}) {
  return (
    <span
      className={cx(
        "inline-flex items-center rounded-full px-2 py-px text-[11px] leading-4 font-medium",
        tone === "ok" && "bg-green-600/10 text-green-700 dark:bg-green-400/15 dark:text-green-300",
        tone === "warn" &&
          "bg-yellow-500/15 text-yellow-800 dark:bg-yellow-400/15 dark:text-yellow-200",
        tone === "bad" && "bg-red-600/10 text-red-700 dark:bg-red-400/15 dark:text-red-300",
        tone === "neutral" && "bg-surface-strong text-ink-muted",
      )}
    >
      {children}
    </span>
  );
}

function CertificateCard({
  cert,
  index,
  total,
  now,
}: {
  cert: ExtraCaCertificate;
  index: number;
  total: number;
  now: number;
}) {
  const expiry = expiryOf(cert, now);
  const skipped = Boolean(cert.problem);
  const expired = expiry.kind === "expired";
  const bad = skipped || !cert.isCA || expired;
  const label = skipped
    ? m.extra_ca_badge_unused()
    : expired
      ? m.extra_ca_badge_expired()
      : expiry.kind === "soon"
        ? m.extra_ca_badge_expiring()
        : expiry.kind === "future"
          ? m.extra_ca_badge_not_yet()
          : null;
  const rows: [string, React.ReactNode, string?][] = [
    [m.extra_ca_subject(), cert.subject],
    [m.extra_ca_issuer(), cert.issuer],
    [
      expired ? m.extra_ca_expired_on() : m.extra_ca_expires(),
      <span
        key="date"
        className={cx(expired && "text-danger-ink line-through")}
        data-testid="extra-ca-expires"
      >
        {formatDate(cert.notAfter)}
      </span>,
    ],
    [m.extra_ca_sha256(), cert.fingerprint, "font-mono text-[11.5px] leading-4 pt-px"],
    [
      m.extra_ca_authority(),
      cert.isCA ? (
        <Pill tone="ok">{m.extra_ca_yes()}</Pill>
      ) : (
        <Pill tone="bad">{m.extra_ca_no()}</Pill>
      ),
    ],
  ];
  return (
    <div
      data-testid="extra-ca-card"
      className={cx(
        "rounded-[10px] bg-column px-3.5 py-3 ring-1 ring-line ring-inset",
        !bad &&
          expiry.kind !== "valid" &&
          "border-l-4 border-yellow-500 ring-[1.5px] ring-yellow-500/70",
        bad &&
          "border-l-4 border-danger bg-red-600/10 ring-[1.5px] ring-danger/70 dark:bg-red-400/15",
      )}
    >
      <div className="mb-2 flex items-center justify-between gap-2 text-[13px] font-medium text-ink">
        <span>
          {total > 1
            ? m.extra_ca_certificate_of({ index: index + 1, total })
            : m.extra_ca_certificate()}
        </span>
        {label && <Pill tone={skipped || expired ? "bad" : "warn"}>{label}</Pill>}
      </div>
      {skipped ? (
        <p
          role="status"
          data-testid="extra-ca-skipped"
          className="mb-2.5 text-[12.5px] leading-[18px] font-semibold text-danger-ink"
        >
          {problemText(cert.problem)}
        </p>
      ) : (
        <ExpiryMessage cert={cert} now={now} />
      )}
      <dl className="grid grid-cols-1 text-[12.5px] leading-[18px]">
        {rows.map(([term, value, extra]) => (
          <div key={term} className="mb-1.5 last:mb-0">
            <dt className="text-ink-subtle">{term}</dt>
            <dd className={cx("m-0 min-w-0 break-words text-ink", extra)}>{value}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

export function ExtraCaSection() {
  const { send } = useJsonRpc();
  const { navigateTo } = useDeviceUiNavigation();
  const { setFailsafeMode } = useFailsafeModeStore();

  const [saved, setSaved] = useState<ExtraCaState | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [text, setText] = useState("");
  // A check belongs to the exact text it was made from.
  const [check, setCheck] = useState<{ text: string; result: ExtraCaCheck } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [op, setOp] = useState<Op>("idle");
  const [rebooting, setRebooting] = useState(false);
  const [dropping, setDropping] = useState(false);
  const [confirmRemove, setConfirmRemove] = useState(false);
  // The user chose to replace a usable file: it stays until the new one is saved.
  const [replacing, setReplacing] = useState(false);
  const [confirmReplace, setConfirmReplace] = useState(false);
  const [clock, setClock] = useState(() => Date.now());
  const [offset, setOffset] = useState(0);
  const fileInput = useRef<HTMLInputElement>(null);
  const region = useRef<HTMLDivElement>(null);
  const errorId = useId();

  // Every edit, upload and clear takes a new number. An answer or a file that
  // arrives for an older number is dropped.
  const inputRev = useRef(0);
  const [reads] = useState(latestOnly);
  const opRef = useRef<Op>("idle");
  const busy = op !== "idle" || rebooting;
  const now = clock + offset;

  const startOp = (next: Op) => {
    opRef.current = next;
    setOp(next);
  };

  // One call with a bounded wait. A failed send or a missing answer is a failure, not a wait.
  const call = useCallback(
    (method: string, params: unknown) =>
      new Promise<Reply>(resolve => {
        let done = false;
        const finish = (reply: Reply) => {
          if (done) return;
          done = true;
          window.clearTimeout(timer);
          resolve(reply);
        };
        const timer = window.setTimeout(
          () => finish({ ok: false, message: m.extra_ca_error_timeout() }),
          RPC_TIMEOUT_MS,
        );
        void Promise.resolve(
          send(method, params, (resp: JsonRpcResponse) =>
            finish(
              "error" in resp
                ? { ok: false, message: errorText(resp) }
                : { ok: true, result: resp.result },
            ),
          ),
        ).then(sent => {
          if (!sent) finish({ ok: false, message: m.extra_ca_error_unsent() });
        });
      }),
    [send],
  );

  const applyState = useCallback((state: ExtraCaState) => {
    setSaved(state);
    setLoadError(null);
    setOffset(clockOffset(state.now, Date.now()));
    setClock(Date.now());
    // A confirmation for a file that is gone is not about anything any more.
    if (state.status === "absent") setConfirmRemove(false);
    // Nor is a replacement of a file that is no longer usable.
    if (!canReplace(state)) {
      setReplacing(false);
      setConfirmReplace(false);
    }
  }, []);

  const load = useCallback(async () => {
    const isCurrent = reads.take();
    const reply = await call("getExtraCA", {});
    if (!isCurrent()) return; // a newer answer or a change decides
    if (!reply.ok) {
      setLoadError(reply.message);
      return;
    }
    applyState(reply.result as ExtraCaState);
  }, [call, applyState, reads]);

  // Read the file when the page opens, when the connection comes back, and when
  // the user returns to the page. A change over SSH shows up that way.
  useEffect(() => {
    void load();
    const refresh = () => {
      if (document.visibilityState === "visible" && opRef.current === "idle") void load();
    };
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [load]);

  // Expiry is judged on the device clock and re-judged while the page stays open.
  useEffect(() => {
    const timer = window.setInterval(() => setClock(Date.now()), CLOCK_TICK_MS);
    return () => window.clearInterval(timer);
  }, []);

  const settle = () => {
    window.setTimeout(() => region.current?.focus(), 50);
  };

  const edit = (next: string) => {
    inputRev.current++;
    setText(next);
    setCheck(null);
    setError(null);
  };

  const readFile = (file: File | undefined) => {
    if (!file || busy) return;
    const ticket = ++inputRev.current;
    setCheck(null);
    if (file.size > EXTRA_CA_MAX_INPUT_BYTES) {
      setError(checkError("too_large", []));
      return;
    }
    file
      .text()
      .then(content => {
        if (ticket !== inputRev.current) return;
        setText(content);
        setError(null);
      })
      .catch(() => {
        if (ticket === inputRev.current) setError(m.extra_ca_file_failed());
      });
  };

  const runCheck = async () => {
    if (busy) return;
    setCheck(null);
    setError(null);
    if (!text.trim()) {
      setError(m.extra_ca_error_empty());
      return;
    }
    if (inputBytes(text) > EXTRA_CA_MAX_INPUT_BYTES) {
      setError(checkError("too_large", []));
      return;
    }
    const rev = inputRev.current;
    const submitted = text;
    startOp("checking");
    const reply = await call("checkExtraCA", { pem: submitted });
    startOp("idle");
    if (rev !== inputRev.current) return; // the text changed: this answer is about other text
    if (!reply.ok) {
      setError(m.extra_ca_check_failed({ error: reply.message }));
      return;
    }
    const result = reply.result as ExtraCaCheck;
    setOffset(clockOffset(result.now, Date.now()));
    setClock(Date.now());
    setCheck({ text: submitted, result });
    if (result.error) setError(checkError(result.error, result.certificates));
  };

  // What was checked is what is saved: the device refuses if its own reading differs.
  const checked = check && check.text === text ? check.result : null;
  const canSave = !busy && checked !== null && !checked.error && checked.certificates.length > 0;

  const save = async () => {
    if (!canSave || !checked) return;
    startOp("saving");
    const reply = await call("setExtraCA", {
      pem: text,
      fingerprints: checked.certificates.map(cert => cert.fingerprint),
    });
    startOp("idle");
    reads.invalidate(); // a read sent before this answer may show the old file
    setConfirmReplace(false);
    if (!reply.ok) {
      notifications.error(m.extra_ca_save_failed({ error: reply.message }));
      void load(); // the file may have changed anyway
      return;
    }
    applyState(reply.result as ExtraCaState);
    setReplacing(false);
    edit("");
    settle();
  };

  const remove = async () => {
    if (busy) return;
    startOp("removing");
    const reply = await call("removeExtraCA", {});
    startOp("idle");
    reads.invalidate();
    setConfirmRemove(false);
    if (!reply.ok) {
      notifications.error(m.extra_ca_remove_failed({ error: reply.message }));
      void load();
      return;
    }
    applyState(reply.result as ExtraCaState);
    settle();
  };

  // The app cannot restart itself, so this reboots the device, as the general settings do.
  // It counts as under way once the device has answered.
  const reboot = async () => {
    if (busy) return;
    startOp("reboot");
    const reply = await call("reboot", { force: true });
    startOp("idle");
    if (!reply.ok) {
      notifications.error(m.extra_ca_reboot_failed({ error: reply.message }));
      return;
    }
    setRebooting(true);
    await sleep(REBOOT_REDIRECT_DELAY_MS);
    setFailsafeMode(false, "");
    navigateTo("/");
  };

  const certificates = checked?.certificates ?? [];
  const saveExpired = canSave && hasExpired(certificates, now);
  const installed = saved?.certificates ?? [];
  const path = saved?.path || EXTRA_CA_PATH;
  const usable = usableCertificates(installed).length;
  const showEditor = saved !== null && showsEditor(saved, replacing);

  const removeButton = (
    <Button
      size="SM"
      theme="lightDanger"
      type="button"
      text={m.extra_ca_remove()}
      data-testid="extra-ca-remove"
      disabled={busy}
      onClick={() => setConfirmRemove(true)}
    />
  );

  const replaceButton = (
    <Button
      size="SM"
      theme="light"
      type="button"
      text={replacing ? m.extra_ca_replace_cancel() : m.extra_ca_replace()}
      data-testid={replacing ? "extra-ca-replace-cancel" : "extra-ca-replace"}
      disabled={busy}
      onClick={() => {
        setReplacing(!replacing);
        edit("");
      }}
    />
  );

  let notice: React.ReactNode = null;
  if (rebooting) {
    notice = (
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 text-[13px]">
        <span className="flex items-center gap-2" data-testid="extra-ca-rebooting">
          <LoadingSpinner className="size-4" />
          {m.extra_ca_notice_rebooting()}
        </span>
        <Button size="XS" theme="primary" type="button" disabled text={m.extra_ca_reboot_now()} />
      </div>
    );
  } else if (saved?.restartNeeded) {
    notice = (
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 text-[13px]">
        <span className="flex items-center gap-2" data-testid="extra-ca-pending">
          <span className="size-1.5 shrink-0 rounded-full bg-accent" />
          {m.extra_ca_notice_pending()}
        </span>
        <Button
          size="XS"
          theme="primary"
          type="button"
          text={m.extra_ca_reboot_now()}
          data-testid="extra-ca-reboot"
          disabled={busy}
          loading={op === "reboot"}
          onClick={() => void reboot()}
        />
      </div>
    );
  } else if (saved?.status === "ok") {
    notice = (
      <span className="flex items-center gap-2 text-[13px]" data-testid="extra-ca-active">
        <span className="size-1.5 shrink-0 rounded-full bg-green-500" />
        {m.extra_ca_notice_active()}
      </span>
    );
  }

  let body: React.ReactNode;
  if (saved === null) {
    body = loadError ? (
      <div
        className="flex flex-wrap items-center justify-between gap-2"
        data-testid="extra-ca-load-error"
      >
        <p role="alert" className="text-[13px] leading-5 text-danger-ink">
          {m.extra_ca_load_failed({ error: loadError })}
        </p>
        <Button
          size="SM"
          theme="light"
          type="button"
          text={m.extra_ca_retry()}
          data-testid="extra-ca-retry"
          onClick={() => {
            setLoadError(null);
            void load();
          }}
        />
      </div>
    ) : (
      <span
        className="flex items-center gap-2 text-[13px] text-ink-subtle"
        data-testid="extra-ca-loading"
      >
        <LoadingSpinner className="size-4" />
        {m.extra_ca_loading()}
      </span>
    );
  } else {
    body = (
      <>
        {saved.status === "ok" ? (
          <SettingsItem
            title={usable > 1 ? m.extra_ca_installed_many() : m.extra_ca_installed_one()}
            description={
              saved.total > 1
                ? m.extra_ca_installed_count({ count: saved.total, path })
                : m.extra_ca_installed_path({ path })
            }
            badge={saved.restartNeeded ? m.extra_ca_badge_pending() : m.extra_ca_badge_active()}
            badgeTheme={saved.restartNeeded ? "warning" : "success"}
            action={
              <div className="flex flex-wrap justify-end gap-2">
                {canReplace(saved) && replaceButton}
                {removeButton}
              </div>
            }
          />
        ) : saved.status === "unusable" ? (
          <SettingsItem
            title={m.extra_ca_unusable_title()}
            description={unusableText(saved.reason)}
            badge={m.extra_ca_badge_unused()}
            badgeTheme="danger"
            action={saved.canRemove ? removeButton : undefined}
          />
        ) : saved.restartNeeded ? (
          <SettingsItem
            title={m.extra_ca_removed_title()}
            description={m.extra_ca_removed_description()}
          />
        ) : (
          <SettingsItem
            title={m.extra_ca_intro_title()}
            description={m.extra_ca_intro_description()}
          />
        )}
        {installed.length > 0 && (
          <div className="space-y-2" data-testid="extra-ca-installed">
            {installed.length > 1 && (
              <div className="text-xs font-medium text-ink-subtle">
                {m.extra_ca_saved_many({ count: saved.total })}
              </div>
            )}
            {installed.map((cert, index) => (
              <CertificateCard
                key={`${cert.fingerprint}-${index}`}
                cert={cert}
                index={index}
                total={installed.length}
                now={now}
              />
            ))}
          </div>
        )}
        {saved.unreadable > 0 && (
          <p
            className="text-[12.5px] leading-[18px] text-danger-ink"
            data-testid="extra-ca-unreadable"
          >
            {m.extra_ca_unreadable_blocks({ count: saved.unreadable })}
          </p>
        )}
        {showEditor && (
          <>
            <div className="space-y-3">
              <input
                ref={fileInput}
                type="file"
                accept=".pem,.crt,.cer,text/plain"
                className="hidden"
                data-testid="extra-ca-file"
                onChange={e => {
                  const file = e.target.files?.[0];
                  e.target.value = "";
                  readFile(file);
                }}
              />
              <div
                className={cx(
                  "rounded-lg transition-shadow duration-150",
                  dropping && "ring-2 ring-accent/60",
                )}
                onDragOver={e => {
                  e.preventDefault();
                  setDropping(true);
                }}
                onDragLeave={() => setDropping(false)}
                onDrop={e => {
                  e.preventDefault();
                  setDropping(false);
                  readFile(e.dataTransfer.files[0]);
                }}
              >
                <TextAreaWithLabel
                  label={m.extra_ca_pem_label()}
                  description={m.extra_ca_pem_description()}
                  rows={6}
                  spellCheck={false}
                  autoComplete="off"
                  className="font-mono text-xs"
                  placeholder={"-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----"}
                  value={text}
                  readOnly={busy}
                  data-testid="extra-ca-pem"
                  aria-invalid={error ? "true" : "false"}
                  aria-describedby={error ? errorId : undefined}
                  onChange={e => edit(e.target.value)}
                />
                {error && (
                  <p
                    id={errorId}
                    role="alert"
                    data-testid="extra-ca-error"
                    className="mt-[6px] text-[13px] leading-normal text-danger-ink"
                  >
                    {error}
                  </p>
                )}
              </div>
              <div className="flex flex-wrap gap-2">
                <Button
                  size="SM"
                  theme="light"
                  type="button"
                  LeadingIcon={UploadSimpleIcon}
                  text={m.extra_ca_upload()}
                  data-testid="extra-ca-upload"
                  disabled={busy}
                  onClick={() => fileInput.current?.click()}
                />
                <Button
                  size="SM"
                  theme="light"
                  type="button"
                  text={m.extra_ca_check()}
                  data-testid="extra-ca-check"
                  disabled={busy}
                  loading={op === "checking"}
                  onClick={() => void runCheck()}
                />
                <Button
                  size="SM"
                  theme="primary"
                  type="button"
                  text={
                    saveExpired
                      ? m.extra_ca_save_expired()
                      : replacing
                        ? m.extra_ca_replace_save()
                        : m.extra_ca_save()
                  }
                  data-testid="extra-ca-save"
                  disabled={!canSave}
                  loading={op === "saving"}
                  onClick={() => (replacing ? setConfirmReplace(true) : void save())}
                />
                <Button
                  size="SM"
                  theme="blank"
                  type="button"
                  text={m.extra_ca_clear()}
                  data-testid="extra-ca-clear"
                  disabled={busy}
                  onClick={() => edit("")}
                />
              </div>
            </div>
            <div
              role="status"
              data-testid="extra-ca-count"
              className="text-xs font-medium text-ink-subtle empty:hidden"
            >
              {certificates.length === 0
                ? null
                : certificates.length === 1
                  ? m.extra_ca_found_one()
                  : m.extra_ca_found_many({ count: certificates.length })}
            </div>
            {certificates.length > 0 && (
              <div className="space-y-2" data-testid="extra-ca-preview">
                {certificates.map((cert, index) => (
                  <CertificateCard
                    key={`${cert.fingerprint}-${index}`}
                    cert={cert}
                    index={index}
                    total={certificates.length}
                    now={now}
                  />
                ))}
              </div>
            )}
          </>
        )}
      </>
    );
  }

  return (
    <>
      <SettingsSection
        title={m.extra_ca_title()}
        description={m.extra_ca_description()}
        footer={m.extra_ca_footer({ path })}
      >
        {body}
        <div ref={region} role="status" tabIndex={-1} className="outline-none">
          {notice}
        </div>
      </SettingsSection>

      <ConfirmDialog
        open={confirmRemove}
        onClose={() => setConfirmRemove(false)}
        title={m.extra_ca_remove_title()}
        description={m.extra_ca_remove_description()}
        variant="danger"
        confirmText={m.extra_ca_remove()}
        isConfirming={op === "removing"}
        onConfirm={() => void remove()}
      />

      <ConfirmDialog
        open={confirmReplace}
        onClose={() => setConfirmReplace(false)}
        title={m.extra_ca_replace_title()}
        description={m.extra_ca_replace_description()}
        variant="warning"
        confirmText={m.extra_ca_replace_save()}
        isConfirming={op === "saving"}
        onConfirm={() => void save()}
      />
    </>
  );
}
