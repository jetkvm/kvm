type Params = Record<string, unknown>;

interface Certificate {
  subject: string;
  issuer: string;
  notBefore: string;
  notAfter: string;
  fingerprint: string;
  isCA: boolean;
  problem?: string;
}

interface Check {
  certificates: Certificate[];
  error?: string;
  now: string;
}

export interface ExtraCaFile {
  status: "absent" | "ok" | "unusable";
  reason?: string;
  certificates: Certificate[];
  total: number;
  unreadable: number;
  canRemove: boolean;
  path: string;
  restartNeeded: boolean;
  loaded: number;
  now: string;
}

const PATH = "/userdata/jetkvm/extra-ca.pem";
const DAY = 86_400_000;
const STORAGE = "lab:extra-ca";
const MAX_INPUT = 128 * 1024;
const MAX_CERTS = 16;

// Invented certificates. The text of a "certificate" starts with MIIDemo and a
// name from this table; any other body is an ordinary CA that is valid for two years.
const known: Record<string, { subject: string; issuer: string; days: number; isCA: boolean }> = {
  ROOTAAA: {
    subject: "CN=Example Internal Root CA, O=Example",
    issuer: "CN=Example Internal Root CA, O=Example",
    days: 1095,
    isCA: true,
  },
  ISSUEBB: {
    subject: "CN=Example Issuing CA 1, O=Example",
    issuer: "CN=Example Internal Root CA, O=Example",
    days: 548,
    isCA: true,
  },
  LEAFCCC: {
    subject: "CN=kvm.example.lan, O=Example",
    issuer: "CN=Example Issuing CA 1, O=Example",
    days: 200,
    isCA: false,
  },
  SOONDDD: {
    subject: "CN=Example Lab Root CA, O=Example",
    issuer: "CN=Example Lab Root CA, O=Example",
    days: 12,
    isCA: true,
  },
  LATEEEE: {
    subject: "CN=Example Legacy Root CA, O=Example",
    issuer: "CN=Example Legacy Root CA, O=Example",
    days: -20.5,
    isCA: true,
  },
  FUTUREE: {
    subject: "CN=Example Next Root CA, O=Example",
    issuer: "CN=Example Next Root CA, O=Example",
    days: 900,
    isCA: true,
  },
};

function fingerprint(text: string) {
  let h = 2166136261;
  let out = "";
  for (let i = 0; i < 8; i++) {
    for (let j = 0; j < text.length; j++) {
      h ^= text.charCodeAt(j) + i;
      h = Math.imul(h, 16777619) >>> 0;
    }
    out += ("00000000" + h.toString(16)).slice(-8);
  }
  return out.toUpperCase().match(/.{2}/g)!.join(":");
}

export function demoPem(token: string) {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
  let body = `MIIDemo${token}`;
  for (let i = 0; body.length < 190; i++)
    body += alphabet[(token.charCodeAt(i % token.length) + i * 7) % 64];
  return `-----BEGIN CERTIFICATE-----\n${body.match(/.{1,64}/g)!.join("\n")}\n-----END CERTIFICATE-----\n`;
}

const sections = (text: string) =>
  [...text.matchAll(/-----BEGIN CERTIFICATE-----([\s\S]*?)-----END CERTIFICATE-----/g)].map(match =>
    match[1].replace(/\s+/g, ""),
  );

function details(text: string): Certificate[] {
  const seen = new Set<string>();
  return sections(text).map((body, index) => {
    const name = Object.keys(known).find(key => body.startsWith(`MIIDemo${key}`));
    const base = name
      ? known[name]
      : {
          subject: `CN=Example Imported CA ${index + 1}, O=Example`,
          issuer: `CN=Example Imported CA ${index + 1}, O=Example`,
          days: 730,
          isCA: true,
        };
    const print = fingerprint(body);
    const entry: Certificate = {
      subject: base.subject,
      issuer: base.issuer,
      notBefore: new Date(Date.now() + (name === "FUTUREE" ? 3 : -30) * DAY).toISOString(),
      notAfter: new Date(Date.now() + base.days * DAY).toISOString(),
      fingerprint: print,
      isCA: base.isCA,
    };
    if (!base.isCA) entry.problem = "not_ca";
    else if (seen.has(print)) entry.problem = "duplicate";
    seen.add(print);
    return entry;
  });
}

function check(text: string): Check {
  const now = new Date().toISOString();
  if (!text.trim()) return { certificates: [], error: "empty", now };
  if (text.length > MAX_INPUT) return { certificates: [], error: "too_large", now };
  const certificates = details(text);
  if (certificates.length > MAX_CERTS) return { certificates: [], error: "too_many", now };
  if (/-----BEGIN (?!CERTIFICATE)[A-Z ]+-----/.test(text))
    return { certificates, error: "other_block", now };
  if ((text.match(/-----BEGIN /g) ?? []).length > certificates.length)
    return { certificates, error: "malformed", now };
  if (certificates.length === 0) return { certificates, error: "invalid", now };
  const problem = certificates.find(cert => cert.problem)?.problem;
  return problem ? { certificates, error: problem, now } : { certificates, now };
}

/** What the file looks like when it holds these demo certificates. */
export function extraCaFile(tokens: string[], patch: Partial<ExtraCaFile> = {}): ExtraCaFile {
  const certificates = details(tokens.map(demoPem).join(""));
  return {
    status: tokens.length ? "ok" : "absent",
    certificates,
    total: certificates.length,
    unreadable: 0,
    canRemove: tokens.length > 0,
    path: PATH,
    restartNeeded: false,
    loaded: certificates.filter(cert => !cert.problem).length,
    now: new Date().toISOString(),
    ...patch,
  };
}

export function createExtraCa(values: Params, scenario: string, rebooted: boolean) {
  const current = () => values.getExtraCA as ExtraCaFile;
  // One file per scenario: the frames of a tab share the session storage.
  let key = `${STORAGE}:${scenario}`;
  const remember = () => window.sessionStorage.setItem(key, JSON.stringify(current()));

  // The file outlives reloads. After a reboot, what is in it is what the app loaded.
  const stored = window.sessionStorage.getItem(key);
  if (stored) values.getExtraCA = JSON.parse(stored) as ExtraCaFile;
  if (rebooted && (stored || current().restartNeeded)) {
    values.getExtraCA = {
      ...current(),
      restartNeeded: false,
      loaded: current().certificates.filter(cert => !cert.problem).length,
    };
    remember();
  }

  const fail = (data: string): never => {
    throw { code: -32603, message: "Internal error", data };
  };

  /** A scenario that is loaded anew starts from its own file. */
  const reset = (next: string) => {
    key = `${STORAGE}:${next}`;
    window.sessionStorage.removeItem(key);
  };

  const actions = {
    getExtraCA: () => ({ ...current(), now: new Date().toISOString() }),
    checkExtraCA: ({ pem }: Params) => check(String(pem)),
    setExtraCA: ({ pem, fingerprints }: Params) => {
      const result = check(String(pem));
      if (result.error) fail(`the certificates cannot be saved: ${result.error}`);
      const seen = result.certificates.map(cert => cert.fingerprint).join(",");
      if (seen !== (fingerprints as string[]).join(","))
        fail("the certificates are not the ones that were checked");
      values.getExtraCA = {
        ...current(),
        status: "ok",
        reason: undefined,
        certificates: result.certificates,
        total: result.certificates.length,
        unreadable: 0,
        canRemove: true,
        restartNeeded: true,
      };
      remember();
      return { ...current(), now: new Date().toISOString() };
    },
    removeExtraCA: () => {
      values.getExtraCA = {
        ...current(),
        status: "absent",
        reason: undefined,
        certificates: [],
        total: 0,
        unreadable: 0,
        canRemove: false,
        restartNeeded: current().loaded > 0,
      };
      remember();
      return { ...current(), now: new Date().toISOString() };
    },
  };

  return { actions, reset };
}
