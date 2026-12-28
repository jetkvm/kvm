#!/usr/bin/env node
import { fileURLToPath } from 'node:url';
import { HID_KEYS } from './hosts.mjs';
import { HOST_LINE_GRACE_MS, KEY_ANSWER_MS, KEY_LOST_MS, MOVE_LOST_MS, readRows } from './judge.mjs';

export function parseReport(line, readAt) {
  const [what, time] = line.trim().split(' ');
  if (what !== '.' && !/^[pm]\d+$/.test(what)) return null;
  const hostMs = what.startsWith('m') && time !== undefined && time !== '' && Number.isFinite(Number(time)) ? Number(time) : null;
  return [what, hostMs, readAt];
}

export function watchKeyStates(holdMs = 500) {
  const states = [];
  window.__combinedLoadKeyStates = states;
  const down = new Map();   // usage -> the timer that releases it
  const release = usage => {
    if (!down.has(usage)) return;
    clearTimeout(down.get(usage));
    down.delete(usage);
    window.__kvmTestHooks?.sendKeypress(usage, false);
  };
  window.__combinedLoadKeys = {
    press: usage => {
      const at = Date.now();
      release(usage);
      window.__kvmTestHooks.sendKeypress(usage, true);
      down.set(usage, setTimeout(() => release(usage), holdMs));
      return at;
    },
    releaseAll: () => { for (const usage of [...down.keys()]) release(usage); },
  };
  const keep = (at, keys) => {
    states.push([at, keys]);
    if (states.length > 1000) states.shift();
    for (const usage of keys) release(usage);
  };
  const onMessage = async event => {
    const at = Date.now();
    if (typeof event.data === 'string') {
      if (!event.data.includes('keysDownState')) return;
      try {
        const message = JSON.parse(event.data);
        if (message.method === 'keysDownState') keep(at, Array.from(message.params?.keys ?? []));
      } catch {
      }
      return;
    }
    const bytes = new Uint8Array(event.data instanceof Blob ? await event.data.arrayBuffer() : event.data);
    if (bytes[0] === 0x33) keep(at, Array.from(bytes.slice(2)));
  };
  const create = RTCPeerConnection.prototype.createDataChannel;
  RTCPeerConnection.prototype.createDataChannel = function (label, ...rest) {
    const channel = create.call(this, label, ...rest);
    if (label === 'hidrpc' || label === 'rpc') channel.addEventListener('message', onMessage);
    return channel;
  };
}

export function moveHand([periodMs, movesMs, restsMs, places, y]) {
  window.__combinedLoadMouse?.stop();
  const sent = [];
  const start = performance.now();
  let period = '';
  let count = 0;
  const timer = setInterval(() => {
    const elapsed = performance.now() - start;
    const movement = Math.floor(elapsed / (movesMs + restsMs));
    const inMovement = elapsed % (movesMs + restsMs);
    const now = `${movement}:${Math.floor(inMovement / periodMs)}`;
    if (inMovement >= movesMs || now === period) return;
    period = now;
    const x = places.first + (count++ % places.count) * places.step;
    sent.push([x, Date.now(), movement]);
    window.__kvmTestHooks?.sendAbsMouseMove(x, y, 0);
  }, periodMs / 4);
  window.__combinedLoadMouse = { stop: () => clearInterval(timer), take: () => sent.splice(0) };
}

export function keyAnswers({ answerMs = KEY_ANSWER_MS } = {}) {
  let sends = [];   // not yet judged, oldest first
  return {
    send: (usage, at) => { sends.push({ usage, at, latencyMs: null }); },
    states: list => {
      for (const [at, keys] of list) {
        for (const send of sends) {
          if (send.at <= at && keys.includes(send.usage)) send.latencyMs = Math.min(send.latencyMs ?? Infinity, at - send.at);
        }
      }
    },
    judge: now => {
      const judged = send => send.latencyMs !== null || send.at <= now - answerMs;
      const keys = sends.filter(judged).map(send => [send.usage, send.at, send.latencyMs]);
      sends = sends.filter(send => !judged(send));
      return keys;
    },
  };
}

export function hostKeys({ lostMs = KEY_LOST_MS } = {}) {
  let sends = [];   // not yet judged and not reported, oldest first
  return {
    send: (usage, at) => { sends.push({ usage, at }); },
    report: (usage, readAt) => {
      sends = sends.filter(send => send.usage !== usage || send.at > readAt || readAt - send.at > lostMs);
    },
    judge: now => {
      const lost = sends.filter(send => send.at <= now - lostMs).map(send => ({ usage: send.usage, sentAt: send.at }));
      sends = sends.filter(send => send.at > now - lostMs);
      return lost;
    },
  };
}

export function hostMoves({ lostMs = MOVE_LOST_MS, graceMs = HOST_LINE_GRACE_MS } = {}) {
  const sends = [];            // not yet judged, oldest first
  const reports = new Map();   // place -> the newest report of it that no send has taken
  let mouseLost = 0;
  let last = null;             // the newest judged move that the host got: { movement, hostMs }
  return {
    send: (x, at, movement) => { sends.push({ x, at, movement }); },
    report: (x, hostMs, readAt) => { reports.set(x, { hostMs, readAt }); },
    judge: now => {
      let gap = null;
      while (sends.length && sends[0].at <= now - lostMs - graceMs) {
        const send = sends.shift();
        const report = reports.get(send.x);
        if (!report || report.readAt < send.at) {
          mouseLost++;
          continue;
        }
        reports.delete(send.x);
        if (last?.movement === send.movement && last.hostMs !== null && report.hostMs !== null &&
            (gap === null || report.hostMs - last.hostMs > gap.ms)) {
          gap = { ms: report.hostMs - last.hostMs, at: send.at };
        }
        last = { movement: send.movement, hostMs: report.hostMs };
      }
      for (const [x, report] of reports) {
        if (report.readAt < now - 2 * (lostMs + graceMs)) reports.delete(x);
      }
      return { mouseLost, mouseGapMs: gap && Math.round(gap.ms * 10) / 10, gapAt: gap?.at ?? null };
    },
  };
}

export function hostInput(samples, { lostMs = MOVE_LOST_MS, graceMs = HOST_LINE_GRACE_MS, keyLostMs = KEY_LOST_MS } = {}) {
  const runs = [];
  let run = null;
  for (const sample of samples) {
    if (!sample.state?.hid) {
      if (run) run.offAt = sample.t;
      run = null;
      continue;
    }
    if (!run) runs.push(run = { samples: [], offAt: null });
    run.samples.push(sample);
  }
  return runs.map(({ samples: run, offAt }) => {
    const host = hostKeys({ lostMs: keyLostMs });
    const mouse = hostMoves({ lostMs, graceMs });
    const hid = run.map(sample => sample.loads?.hid).filter(Boolean);
    let lostKeys = [];
    const events = [
      ...hid.flatMap(one => one.sends ?? []).map(([usage, sentAt]) => [sentAt, 0, () => host.send(usage, sentAt)]),
      ...hid.flatMap(one => one.moves ?? []).map(([x, sentAt, movement]) => [sentAt, 0, () => mouse.send(x, sentAt, movement)]),
      ...hid.flatMap(one => one.reports ?? []).map(([what, hostMs, readAt]) => [readAt, 1, () => {
        if (what.startsWith('p')) host.report(Number(what.slice(1)), readAt);
        if (what.startsWith('m')) mouse.report(Number(what.slice(1)), hostMs, readAt);
      }]),
    ].sort((a, b) => a[0] - b[0] || a[1] - b[1]);
    let next = 0;
    let lost = 0;
    let first = true;
    let gap = null;   // the longest time between two moves since the entry before: { ms, at }
    const entries = [];
    for (const sample of run) {
      const end = sample === run.at(-1) ? Infinity : sample.t;
      while (next < events.length && events[next][0] <= end) events[next++][2]();
      lostKeys.push(...host.judge(end === Infinity ? Math.max(sample.t, events.at(-1)?.[0] ?? sample.t, offAt ?? sample.t) : end));
      const { mouseLost, mouseGapMs, gapAt } = mouse.judge(sample.t);
      if (mouseGapMs !== null && (gap === null || mouseGapMs > gap.ms)) gap = { ms: mouseGapMs, at: gapAt };
      if (!sample.loads?.hid) continue;
      entries.push({ sample, first, lostKeys, mouseLost: mouseLost - lost, mouseGapMs: gap?.ms ?? null, gapAt: gap?.at ?? null });
      first = false;
      lostKeys = [];
      lost = mouseLost;
      gap = null;
    }
    return entries;
  }).filter(entries => entries.length);
}

export function hostInputAt(samples, times = {}) {
  return new Map(hostInput(samples, times).flat().map(({ sample, first, lostKeys, mouseLost, mouseGapMs }) => [sample, {
    keysLost: first ? undefined : lostKeys.length,
    mouseMovesLost: first ? undefined : mouseLost,
    mouseGapMs: mouseGapMs ?? undefined,
  }]));
}

export function hidTimes(rows) {
  return hostInput(rows.filter(row => row.state && !row.change)).map(run => ({
    from: run[0].sample.t,
    to: run.at(-1).sample.t,
    keys: run.flatMap(({ sample }) => sample.loads.hid.keys ?? []).map(([usage, sentAt, latencyMs]) => ({ usage, sentAt, latencyMs })),
    lostKeys: run.flatMap(entry => entry.lostKeys),
    moves: run.reduce((sum, { sample }) => sum + (sample.loads.hid.moves?.length ?? 0), 0),
    lostMoves: run.filter(entry => entry.mouseLost > 0).map(entry => ({ t: entry.sample.t, count: entry.mouseLost })),
    gaps: run.filter(entry => entry.mouseGapMs !== null).map(entry => ({ gapMs: entry.mouseGapMs, at: entry.gapAt })),
  }));
}

const NAMES = new Map(HID_KEYS.map(key => [key.usage, key.name]));
const SLOW_MS = 100;
const ms = value => (value === null || value === undefined ? '      -' : value.toFixed(1).padStart(7));

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const [file, option] = process.argv.slice(2);
  if (!file) {
    console.error('usage: hid_times.mjs <recording.jsonl> [--all]');
    process.exit(2);
  }
  const rows = readRows(file);
  const start = rows[0].t;
  const second = t => `${((t - start) / 1000).toFixed(1).padStart(6)} s`;
  const name = usage => NAMES.get(usage) ?? usage;
  for (const { from, to, keys, lostKeys, moves, lostMoves, gaps } of hidTimes(rows)) {
    const latencies = keys.map(key => key.latencyMs).filter(value => value !== null).sort((a, b) => a - b);
    const longest = gaps.reduce((a, b) => (a === null || b.gapMs > a.gapMs ? b : a), null);
    console.log(`hid from ${second(from)} to ${second(to)}`);
    console.log(`  ${keys.length} keys: to the Mini's answer median ${ms(latencies[Math.floor(latencies.length / 2)])} ms, ` +
      `slowest ${ms(latencies.at(-1))} ms; ${keys.length - latencies.length} without an answer; ${lostKeys.length} lost on the way to the host`);
    console.log(`  ${moves} moves: ${lostMoves.reduce((sum, entry) => sum + entry.count, 0)} lost; ` +
      `longest time between two moves on the host ${ms(longest?.gapMs)} ms`);
    for (const key of keys) {
      if (option === '--all' || key.latencyMs === null || key.latencyMs > SLOW_MS) {
        console.log(`at ${second(key.sentAt)}  key ${name(key.usage)}  ${key.latencyMs === null ? 'no answer' : `${ms(key.latencyMs)} ms to the answer`}`);
      }
    }
    for (const key of lostKeys) console.log(`at ${second(key.sentAt)}  key ${name(key.usage)}  lost`);
    for (const entry of lostMoves) console.log(`by ${second(entry.t)}  ${entry.count} moves lost`);
    for (const gap of gaps) if (gap.gapMs > SLOW_MS) console.log(`at ${second(gap.at)}  ${ms(gap.gapMs)} ms between two moves on the host`);
  }
}
