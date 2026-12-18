import dgram from 'node:dgram';
import dns from 'node:dns';
import fs from 'node:fs';
import os from 'node:os';
import { sleep } from './driver.mjs';

const SAMPLE_MS = 1000;
const SOURCE_TIMEOUT_MS = 900;

const METRIC_KEYS = {
  process_start_time_seconds: 'startTimeSeconds',
  process_cpu_seconds_total: 'cpuSecondsTotal',
  process_resident_memory_bytes: 'residentMemoryBytes',
  go_memstats_heap_alloc_bytes: 'heapAllocBytes',
  go_goroutines: 'goroutines',
  process_open_fds: 'openFds',
  process_network_receive_bytes_total: 'netRxBytes',
  process_network_transmit_bytes_total: 'netTxBytes',
};

export function parsePrometheusMetrics(text) {
  if (typeof text !== 'string' || !text.length) return null;
  const parsed = {};
  for (const line of text.split('\n')) {
    if (!line || line.startsWith('#')) continue;
    const space = line.indexOf(' ');
    if (space === -1) continue;
    const name = line.slice(0, space);
    const key = METRIC_KEYS[name];
    if (!key) continue;
    const value = Number(line.slice(space + 1).trim().split(/\s+/)[0]);
    if (Number.isFinite(value)) parsed[key] = value;
  }
  return Object.keys(parsed).length ? parsed : null;
}

const getDeviceStats = async (baseUrl, ms) => {
  const start = Date.now();
  const response = await fetch(new URL('/metrics', baseUrl), { signal: AbortSignal.timeout(ms) });
  if (response.ok) {
    const metrics = parsePrometheusMetrics(await response.text());
    if (metrics) return { ...metrics, answerMs: Date.now() - start };
  }
  const fallback = await fetch(new URL('/device/status', baseUrl), { signal: AbortSignal.timeout(ms) });
  if (!fallback.ok) return null;
  const status = await fallback.json();
  return { isSetup: Boolean(status.isSetup), sku: status.sku ?? null, answerMs: Date.now() - start };
};

export const frameTimes = (read, seen) => {
  const element = document.querySelector('video');
  if (!element?.requestVideoFrameCallback) return null;
  let watch = window.__combinedLoadFrames;
  if (watch?.element !== element) {
    watch = window.__combinedLoadFrames = { element, before: null, times: [], taken: 0, read: undefined };
    const state = watch;
    const onFrame = (now, frame) => {
      state.times.push(Math.round(frame.presentationTime * 10) / 10);
      if (state.times.length > 600) {
        state.before = state.times.shift();
        state.taken = Math.max(0, state.taken - 1);
      }
      element.requestVideoFrameCallback(onFrame);
    };
    element.requestVideoFrameCallback(onFrame);
  }
  if (read < watch.read) return null;
  if (seen === watch.read && watch.taken) {
    watch.before = watch.times[watch.taken - 1];
    watch.times.splice(0, watch.taken);
  }
  if (watch.before === null && !watch.times.length) return null;
  watch.taken = watch.times.length;
  watch.read = read;
  return { before: watch.before, times: [...watch.times], now: Math.round(performance.now() * 10) / 10 };
};

const inboundVideo = async (frames, read, seen) => {
  const pc = window.__kvmTestHooks?._getPeerConnection?.();
  if (!pc) return null;
  const peers = window.__combinedLoadPeers ??= { seen: new WeakMap(), count: 0 };
  if (!peers.seen.has(pc)) peers.seen.set(pc, `${Math.round(performance.timeOrigin)}.${++peers.count}`);
  let video = null;
  (await pc.getStats()).forEach(report => {
    if (report.type === 'inbound-rtp' && report.kind === 'video') video = { ...report };
  });
  return { connectionState: pc.connectionState, peer: peers.seen.get(pc), video, frames: frames(read, seen) };
};
const browserReport = (read, seen) => `(${inboundVideo})(${frameTimes}, ${read}, ${seen})`;

export function withLate(late, sample) {
  if (!late || !sample) return sample;
  const joined = { ...sample };
  for (const [name, list] of Object.entries(late)) {
    if (Array.isArray(list) && Array.isArray(sample[name])) joined[name] = [...list, ...sample[name]];
  }
  return joined;
}

export const routeAddress = async (host, port = 80) => {
  const target = await dns.promises.lookup(host.replace(/^\[|\]$/g, '')).catch(() => null);
  if (!target) return null;
  return new Promise(resolve => {
    const socket = dgram.createSocket(target.family === 6 ? 'udp6' : 'udp4');
    const done = address => {
      socket.close();
      resolve(address && { address, family: target.family });
    };
    socket.once('error', () => done(null));
    socket.connect(port, target.address, () => done(socket.address().address));
  });
};

const linkLocal = address => /^fe[89ab]/i.test(address) || address.startsWith('169.254.');

export async function toolLink(url, { route = routeAddress, interfaces = os.networkInterfaces,
  readFile = file => fs.readFileSync(file, 'utf8') } = {}) {
  const { hostname, port, protocol } = new URL(url);
  const from = await route(hostname, Number(port) || (protocol === 'https:' ? 443 : 80));
  const name = from && Object.entries(interfaces()).find(([, entries]) => entries.some(entry => entry.address === from.address))?.[0];
  if (!name) return null;
  const family = `IPv${from.family}`;
  return {
    name,
    read: () => {
      const count = file => {
        try {
          const value = Number(readFile(`/sys/class/net/${name}/${file}`));
          return Number.isFinite(value) ? value : undefined;
        } catch {
          return undefined;
        }
      };
      const carrier = count('carrier');
      const carrierChanges = count('carrier_changes');
      return {
        ...(carrier === undefined ? {} : { carrier: carrier === 1 }),
        ...(carrierChanges === undefined ? {} : { carrierChanges }),
        address: (interfaces()[name] ?? []).some(entry => entry.family === family && !linkLocal(entry.address)),
      };
    },
  };
}

export function startRecorder(file, { page, url, switches, state, link = null,
  clock = { now: Date.now, sleep }, get = getDeviceStats }) {
  const within = (promise, ms) => Promise.race([promise, clock.sleep(ms).then(() => null)]).catch(() => null);
  const stamp = sample => (sample ? { ...sample, at: clock.now() } : sample);
  const late = new Map();
  let stateChanges = 0;
  let stateBefore = null;
  const ask = (name, sw) => {
    let timedOut = false;
    const asked = stateChanges;
    const answer = Promise.resolve().then(() => sw.sample()).then(stamp);
    answer.then(value => {
      if (timedOut && value && stateChanges === asked) late.set(name, withLate(late.get(name), value));
    }, () => undefined);
    return Promise.race([answer, clock.sleep(SOURCE_TIMEOUT_MS).then(() => { timedOut = true; return null; })]).catch(() => null);
  };
  const out = fs.createWriteStream(file);
  const rows = [];
  const write = row => {
    rows.push(row);
    out.write(JSON.stringify(row) + '\n');
  };
  const record = row => write({ t: clock.now(), ...row });
  let stopped = false;
  let reads = 0;
  let seen = 0;

  const sample = async () => {
    const tick = clock.now();
    const read = ++reads;
    const current = { ...state };
    const key = JSON.stringify(current);
    if (key !== stateBefore) {
      stateChanges++;
      late.clear();
      stateBefore = key;
    }
    const sampled = Object.entries(switches).filter(([name, sw]) => current[name] && sw.sample);
    const [device, browser, ...samples] = await Promise.all([
      within(get(url, SOURCE_TIMEOUT_MS), SOURCE_TIMEOUT_MS),
      within(page.evaluate(browserReport(read, seen)), SOURCE_TIMEOUT_MS),
      ...sampled.map(([name, sw]) => ask(name, sw)),
    ]);
    if (browser) seen = read;
    const loads = Object.fromEntries(sampled.map(([name], index) => {
      const s = withLate(late.get(name), samples[index]);
      if (samples[index]) late.delete(name);
      return [name, s];
    }));
    const load = Math.round(os.loadavg()[0] * 100) / 100;
    write({ t: tick, state: current, device, browser, loads, load, ...(link ? { link: link.read() } : {}) });
    return tick;
  };
  const loop = (async () => {
    while (!stopped) {
      const tick = await sample();
      await clock.sleep(Math.max(0, SAMPLE_MS - (clock.now() - tick)));
    }
    await sample();
  })();

  return {
    record,
    rows,
    stop: async (last = async () => []) => {
      stopped = true;
      await loop;
      for (const row of await last()) record(row);
      await new Promise(resolve => out.end(resolve));
    },
  };
}
