const googleIssuer = "https://accounts.google.com";
const answers = new Map<string, Promise<boolean>>();

async function fetchCloudLoginIsGoogle(cloudApi: string): Promise<boolean> {
  const res = await fetch(`${cloudApi}/oidc/config`);
  if (!res.ok) throw new Error(`GET /oidc/config answered ${res.status}`);
  const { issuer } = (await res.json()) as { issuer?: unknown };
  return typeof issuer !== "string" || issuer === "" || issuer === googleIssuer;
}

/**
 * Whether the cloud's login uses Google. A cloud that does not answer
 * GET /oidc/config with an issuer is older than the other providers, so it
 * uses Google.
 */
export function cloudLoginIsGoogle(cloudApi: string): Promise<boolean> {
  let answer = answers.get(cloudApi);
  if (!answer) {
    answer = fetchCloudLoginIsGoogle(cloudApi).catch(() => {
      answers.delete(cloudApi);
      return true;
    });
    answers.set(cloudApi, answer);
  }
  return answer;
}
