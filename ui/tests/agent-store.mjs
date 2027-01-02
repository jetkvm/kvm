import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";

import { rolldown } from "rolldown";

const src = fileURLToPath(new URL("../src", import.meta.url));
const bundle = await rolldown({
  input: `${src}/hooks/stores.ts`,
  resolve: { alias: { "@": src } },
  transform: { define: { "import.meta.env.DEV": "false" } },
});
const { output } = await bundle.generate({ format: "esm" });
await bundle.close();

globalThis.localStorage = { getItem: () => null };
const { useAgentStore, agentWatching } = await import(
  `data:text/javascript;base64,${Buffer.from(output[0].code).toString("base64")}`
);

const state = useAgentStore.getState;
const { setApiAccess, setVideoShown, applyActivity } = state();
const access = { enabled: true, mcpEnabled: true, personControl: false };
const agent = { token: "agent", client: "codex", action: "click", pointer: { x: 1, y: 2 } };
setVideoShown(true);
assert.equal(state().mcpEnabled, undefined, "wait for the device to report MCP support");
setApiAccess(access);
assert.equal(state().apiEnabled, true);
assert.equal(state().mcpEnabled, true);
applyActivity(agent);
assert.equal(agentWatching(state()), true);

setApiAccess({ ...access, mcpEnabled: false });
assert.equal(state().mcpEnabled, false);
assert.equal(agentWatching(state()), false, "pausing MCP releases input immediately");
assert.equal(state().pointer, null);
applyActivity(agent);
assert.equal(state().active, false, "a late agent event must not bring the overlay back");
setApiAccess(access);
assert.equal(state().active, false, "resuming waits for fresh activity");
applyActivity({ ...agent, token: "another" });
assert.equal(agentWatching(state()), true);
assert.equal(state().otherTokens, 0);

setApiAccess({ ...access, personControl: true });
assert.equal(agentWatching(state()), false);
setApiAccess({ ...access, personControl: true, mcpEnabled: false });
assert.equal(state().personControl, true, "Take control survives pausing MCP");
applyActivity({ token: "script", client: "api", action: "screenshot" });
assert.equal(state().active, true, "HTTP scripts can still report activity");
setApiAccess({ ...access, personControl: true });
assert.equal(state().personControl, true);
assert.equal(agentWatching(state()), false);

setApiAccess({ ...access, enabled: false, personControl: true });
assert.equal(state().apiEnabled, false);
assert.equal(state().mcpEnabled, false, "the global switch takes precedence");
assert.equal(state().personControl, false);
assert.equal(state().active, false);
setApiAccess(access);
setApiAccess(null);
assert.equal(state().mcpEnabled, undefined, "forget the old device on disconnect");
setApiAccess({ enabled: true, personControl: true });
assert.equal(state().mcpEnabled, undefined, "older firmware has no MCP switch");
assert.equal(state().personControl, true);

console.log("Agent store: MCP access, script activity and Take control: OK");
