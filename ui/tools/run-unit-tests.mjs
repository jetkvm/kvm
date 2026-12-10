import { spawnSync } from "node:child_process";
import { readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";

const ui = fileURLToPath(new URL("..", import.meta.url));
const limitSeconds = 120;
const tests = readdirSync(`${ui}/tests`)
  .filter(name => name.endsWith(".mjs"))
  .sort();
const failed = [];

for (const name of tests) {
  const start = Date.now();
  const run = spawnSync(process.execPath, [`tests/${name}`], {
    cwd: ui,
    encoding: "utf8",
    timeout: limitSeconds * 1000,
    killSignal: "SIGKILL",
  });
  const seconds = ((Date.now() - start) / 1000).toFixed(1);
  if (run.status === 0) {
    console.log(`ok   ${name} (${seconds} s)`);
    continue;
  }
  failed.push(name);
  const reason =
    run.error?.code === "ETIMEDOUT"
      ? `no exit after ${limitSeconds} s`
      : `exit ${run.status ?? run.signal}`;
  console.log(`FAIL ${name} (${reason})`);
  console.log(`${run.stdout ?? ""}${run.stderr ?? ""}`);
}

if (failed.length > 0) {
  console.log(`${failed.length} of ${tests.length} unit tests failed: ${failed.join(", ")}`);
  process.exit(1);
}
console.log(`${tests.length} unit tests passed`);
