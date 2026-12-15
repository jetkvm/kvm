const googleIssuer = "https://accounts.google.com";
const answers = new Map<string, Promise<boolean>>();

async function fetchCloudLoginIsGoogle(cloudApi: string): Promise<boolean> {
  try {
    const res = await fetch(`${cloudApi}/oidc/config`);
    const { issuer } = (await res.json()) as { issuer?: unknown };
    return typeof issuer !== "string" || issuer === "" || issuer === googleIssuer;
  } catch {
    return true;
  }
}

export function cloudLoginIsGoogle(cloudApi: string): Promise<boolean> {
  let answer = answers.get(cloudApi);
  if (!answer) {
    answer = fetchCloudLoginIsGoogle(cloudApi);
    answers.set(cloudApi, answer);
  }
  return answer;
}
