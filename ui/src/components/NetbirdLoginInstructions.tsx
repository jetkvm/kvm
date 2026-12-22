import { m } from "@localizations/messages.js";

export function NetbirdLoginInstructions({ code }: { code?: string }) {
  return (
    <>
      {code && (
        <>
          <span className="my-1 block font-mono text-lg font-semibold tracking-wider wrap-anywhere text-ink">
            {code}
          </span>
          {m.netbird_login_verify_code()}
        </>
      )}
      <span className="mt-1 block font-medium text-accent-ink">{m.netbird_login_open()}</span>
    </>
  );
}
