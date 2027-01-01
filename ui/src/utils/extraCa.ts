// The extra certificate authority settings. The device parses and checks the
// certificates; the browser only shows what it reports.

export const EXTRA_CA_PATH = "/userdata/jetkvm/extra-ca.pem";
export const EXTRA_CA_WARNING_DAYS = 30;
// What the device accepts in one request and one saved bundle (extra_ca_rpc.go).
export const EXTRA_CA_MAX_INPUT_BYTES = 128 * 1024;
export const EXTRA_CA_MAX_CERTS = 16;

const DAY_MS = 86_400_000;

export type ExtraCaError =
  | "empty"
  | "too_large"
  | "too_many"
  | "invalid"
  | "malformed"
  | "other_block"
  | "not_ca"
  | "duplicate"
  | "builtin";

export type ExtraCaProblem = "invalid" | "not_ca" | "duplicate" | "builtin";

export interface ExtraCaCertificate {
  subject: string;
  issuer: string;
  notBefore: string;
  notAfter: string;
  fingerprint: string;
  isCA: boolean;
  problem?: ExtraCaProblem;
}

export interface ExtraCaCheck {
  certificates: ExtraCaCertificate[];
  error?: ExtraCaError;
  now: string; // the device clock
}

export type ExtraCaFileStatus = "absent" | "ok" | "unusable";
export type ExtraCaFileReason = "not_regular" | "too_large" | "unreadable" | "no_usable";

export interface ExtraCaState {
  status: ExtraCaFileStatus;
  reason?: ExtraCaFileReason;
  certificates: ExtraCaCertificate[];
  total: number;
  unreadable: number;
  canRemove: boolean;
  path: string;
  restartNeeded: boolean;
  loaded: number; // certificates the running app loaded
  now: string; // the device clock
}

export type ExtraCaExpiry =
  | { kind: "valid" }
  | { kind: "unknown" }
  | { kind: "future"; from: string }
  | { kind: "soon"; days: number }
  | { kind: "expired"; days: number };

/** The device clock minus the browser clock, in ms, as of when the device answered. */
export function clockOffset(deviceNow: string, browserNow: number) {
  const offset = Date.parse(deviceNow) - browserNow;
  return Number.isNaN(offset) ? 0 : offset;
}

/**
 * Where a certificate stands at `now` (device time): not valid yet, valid, valid for 30 days
 * or less (days left, at least 1), or expired (whole days ago, 0 for today). A date that
 * cannot be read is "unknown".
 */
export function expiryOf(
  cert: Pick<ExtraCaCertificate, "notBefore" | "notAfter">,
  now: number,
): ExtraCaExpiry {
  const left = Date.parse(cert.notAfter) - now;
  const start = Date.parse(cert.notBefore);
  if (Number.isNaN(left)) return { kind: "unknown" };
  if (left <= 0) return { kind: "expired", days: Math.floor(-left / DAY_MS) || 0 };
  if (!Number.isNaN(start) && start > now) return { kind: "future", from: cert.notBefore };
  const days = Math.ceil(left / DAY_MS);
  return days <= EXTRA_CA_WARNING_DAYS ? { kind: "soon", days } : { kind: "valid" };
}

export function hasExpired(certificates: ExtraCaCertificate[], now: number) {
  return certificates.some(cert => expiryOf(cert, now).kind === "expired");
}

export function notCaCount(certificates: ExtraCaCertificate[]) {
  return certificates.filter(cert => !cert.isCA).length;
}

/** The size the device sees: UTF-8 bytes of the text. */
export function inputBytes(text: string) {
  return new TextEncoder().encode(text).length;
}

/**
 * Tells whether an answer still counts. `take` numbers a request and makes older
 * ones stale; `invalidate` makes every request so far stale, as after a change
 * to the file.
 */
export function latestOnly() {
  let latest = 0;
  return {
    take() {
      const ticket = ++latest;
      return () => ticket === latest;
    },
    invalidate() {
      latest++;
    },
  };
}

/** A usable file can be replaced in place, if it is one the device can rewrite. */
export function canReplace(state: Pick<ExtraCaState, "status" | "canRemove">) {
  return state.status === "ok" && state.canRemove;
}

/** Whether to offer the text box: nothing usable is saved, or the user chose to replace it. */
export function showsEditor(state: Pick<ExtraCaState, "status" | "canRemove">, replacing: boolean) {
  if (state.status === "absent") return true;
  if (state.status === "unusable") return state.canRemove;
  return replacing && canReplace(state);
}

/** The certificates the device uses from a file: the ones without a problem. */
export function usableCertificates(certificates: ExtraCaCertificate[]) {
  return certificates.filter(cert => !cert.problem);
}
