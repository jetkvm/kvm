// Regression for device events sent the moment the rpc channel opens, before
// the route's useJsonRpc effect has attached its listener.
// Run from ui/: node tests/rpc-held-events.mjs
import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";

import { chromium } from "playwright";
import { rolldown } from "rolldown";
const entry = fileURLToPath(new URL("./rpc-held-events-entry.ts", import.meta.url));
const bundle = await rolldown({
  input: entry,
  transform: { define: { "process.env.NODE_ENV": '"production"' } },
  plugins: [
    {
      name: "test-rpc-store",
      resolveId(source) {
        if (source === entry) return entry;
        if (source === "@hooks/useJsonRpc")
          return fileURLToPath(new URL("../src/hooks/useJsonRpc.ts", import.meta.url));
        if (source === "@hooks/stores") return "\0rpc-store";
      },
      load(id) {
        if (id === "\0rpc-store")
          return `export const useRTCStore = () => window.testStore;
            export const useFailsafeModeStore = () => ({ isFailsafeMode: false, reason: null });`;
        if (id === entry)
          return `
          import { createElement } from 'react';
          import { createRoot } from 'react-dom/client';
          import { flushSync } from 'react-dom';
          import { holdRpcEvents, useJsonRpc } from '../src/hooks/useJsonRpc';
          import { useNetbirdStatus } from '../src/hooks/useNetbirdStatus';
          import { useTailscaleStatus } from '../src/hooks/useTailscaleStatus';
          window.holdRpcEvents = holdRpcEvents;
          const root = createRoot(document.getElementById('root'));
          function Netbird() {
            return useNetbirdStatus().status?.state;
          }
          window.mountNetbird = () => flushSync(() => root.render(createElement(Netbird)));
          function Tailscale() {
            const { status, refresh } = useTailscaleStatus();
            window.refresh = refresh;
            return status?.backendState;
          }
          window.mountTailscale = () => flushSync(() => root.render(createElement(Tailscale)));
          window.deliver = data => flushSync(() =>
            window.testStore.rpcDataChannel.dispatchEvent(new MessageEvent("message", {
              data: JSON.stringify({ jsonrpc: "2.0", ...data }),
            })));
          function Subscriber({ name, receiveHeldEvents }) {
            useJsonRpc(event => window.received.push(name + ":" + event.method), { receiveHeldEvents });
            return null;
          }
          window.render = subscribers => flushSync(() =>
            root.render(subscribers.map(s => createElement(Subscriber, { key: s.name, ...s }))));
        `;
      },
    },
  ],
});
const { output } = await bundle.generate({ format: "iife" });
await bundle.close();
const browser = await chromium.launch({
  executablePath: process.env.CHROME_BIN,
  headless: true,
  args: ["--no-sandbox"],
});
try {
  const page = await browser.newPage();
  await page.setContent('<div id="root"></div>');
  await page.addScriptTag({ content: output[0].code });
  const received = await page.evaluate(() => {
    window.received = [];
    const channel = new EventTarget();
    channel.readyState = "open";
    channel.send = () => {};
    const event = method =>
      channel.dispatchEvent(
        new MessageEvent("message", {
          data: JSON.stringify({ jsonrpc: "2.0", method, params: {} }),
        }),
      );
    // The route creates the channel and holds its events.
    window.holdRpcEvents(channel);
    // The device sends its connect-time events before anything subscribes.
    event("localVersion");
    event("deviceCapabilities");
    window.testStore = { rpcDataChannel: channel };
    // A subscriber without receiveHeldEvents (like ATXPowerControl) does not
    // take them; the route's subscriber does, in order.
    window.render([{ name: "atx" }, { name: "route", receiveHeldEvents: true }]);
    // Later events reach every subscriber once; nothing is replayed again.
    event("usbState");
    window.render([{ name: "atx" }, { name: "route", receiveHeldEvents: true }]);
    return window.received;
  });
  assert.deepEqual(received, [
    "route:localVersion",
    "route:deviceCapabilities",
    "atx:usbState",
    "route:usbState",
  ]);
  console.log("rpc events sent before the route subscribes: OK");

  // Returning from the external login page must recover a missed event.
  // An older reply must never bring back the confirmation code.
  const netbird = await page.evaluate(() => {
    const queries = [];
    window.testStore.rpcDataChannel.send = data => queries.push(JSON.parse(data));
    window.mountNetbird();
    const reply = (index, state) => window.deliver({ id: queries[index].id, result: { state } });
    reply(0, "needs-login");
    document.dispatchEvent(new Event("visibilitychange"));
    window.dispatchEvent(new Event("focus"));
    reply(2, "connecting");
    reply(1, "needs-login");
    const resumed = document.getElementById("root").textContent;
    window.dispatchEvent(new Event("focus"));
    window.deliver({ method: "netbirdStatus", params: { state: "connected" } });
    reply(3, "needs-login");
    const final = document.getElementById("root").textContent;
    window.render([]);
    window.dispatchEvent(new Event("focus"));
    return { resumed, final, requests: queries.length };
  });
  assert.deepEqual(netbird, { resumed: "connecting", final: "connected", requests: 4 });

  // A window focus refresh can finish before the previous status query.
  const states = await page.evaluate(() => {
    const ids = [];
    window.testStore.rpcDataChannel.send = data => ids.push(JSON.parse(data).id);
    window.mountTailscale();
    window.refresh();
    window.deliver({ id: ids[1], result: { backendState: "Stopped" } });
    window.deliver({ id: ids[0], result: { backendState: "Running" } });
    const afterRefresh = document.getElementById("root").textContent;

    window.refresh();
    window.deliver({ method: "tailscaleStatus", params: { backendState: "NeedsLogin" } });
    window.deliver({ id: ids[2], result: { backendState: "Running" } });
    return [afterRefresh, document.getElementById("root").textContent];
  });
  assert.deepEqual(states, ["Stopped", "NeedsLogin"]);

  // An action can complete after the device reconnects. Its refresh must
  // request the post-action status on the new channel.
  const afterReconnect = await page.evaluate(() => {
    const completeAction = window.refresh;
    const channel = new EventTarget();
    const ids = [];
    channel.readyState = "open";
    channel.send = data => ids.push(JSON.parse(data).id);
    window.testStore.rpcDataChannel = channel;
    window.mountTailscale();
    window.deliver({ id: ids[0], result: { backendState: "Stopped" } });
    completeAction();
    window.deliver({ id: ids[1], result: { backendState: "Running" } });
    return document.getElementById("root").textContent;
  });
  assert.equal(afterReconnect, "Running");

  await page.clock.install();
  await page.evaluate(() => {
    window.queries = [];
    window.testStore.rpcDataChannel.send = data => window.queries.push(JSON.parse(data));
    window.deliver({
      method: "tailscaleStatus",
      params: { installed: true, builtin: false, backendState: "Stopped" },
    });
  });
  await page.clock.fastForward(10_000);
  assert.deepEqual(await page.evaluate(() => window.queries.map(q => q.method)), [
    "getTailscaleStatus",
  ]);
  await page.evaluate(() => {
    window.render([]);
    window.deliver({ id: window.queries[0].id, result: { installed: true, builtin: false } });
    window.refresh();
  });
  await page.clock.fastForward(20_000);
  assert.equal(await page.evaluate(() => window.queries.length), 1);
} finally {
  await browser.close();
}
