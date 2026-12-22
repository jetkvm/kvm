import { seededBytes, sha256 } from './content.mjs';
import { checksumIn } from './hosts.mjs';
import { LINE_ANSWER_MS, LINE_PERIOD_MS } from './judge.mjs';

const FILE_BYTES = 1024 * 1024;
const SMALL_FILE_BYTES = 4096;

export const startTerminal = (typed, kind = 'osTerminal', periodMs = 100) => {
  if (Array.isArray(typed)) [typed, kind, periodMs] = typed;
  const state = { kind, bytes: 0, lines: 0, breaks: [], last: 0, rest: '', query: '', wanted: true, channel: null,
    ready: false, sent: 0, answered: 0, pending: new Map(), timed: [], typer: null };
  window.__combinedLoadTerminal = state;
  const decoder = new TextDecoder();
  const encoder = new TextEncoder();
  const open = () => {
    if (!state.wanted) return;
    const peer = window.__kvmTestHooks?._getPeerConnection?.();
    if (!peer || peer.connectionState !== 'connected') return void setTimeout(open, 1000);
    const channel = peer.createDataChannel('guest-terminal');
    channel.binaryType = 'arraybuffer';
    state.channel = channel;
    state.last = 0;
    state.rest = '';
    state.query = '';
    state.ready = false;
    channel.onopen = () => {
      if (!state.wanted) return void channel.close();
      channel.send(JSON.stringify({ rows: 24, cols: 80 }));
      setTimeout(() => {
        if (state.wanted && channel.readyState === 'open') channel.send(encoder.encode(typed));
      }, 1000);
    };
    channel.onmessage = event => {
      if (typeof event.data === 'string') return;
      state.bytes += event.data.byteLength;
      const text = decoder.decode(event.data, { stream: true });
      const seen = state.query + text;
      for (let at = seen.indexOf('\x1b[6n'); at !== -1; at = seen.indexOf('\x1b[6n', at + 4)) {
        channel.send(encoder.encode('\x1b[1;1R'));
      }
      state.query = seen.slice(-3);
      const lines = (state.rest + text).split('\n');
      state.rest = lines.pop();
      for (const line of lines) {
        const plain = line.replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, '').replace(/\x1b\[[0-9;?]*[A-Za-z]/g, '').replace(/\x1b[=>]/g, '');
        if (kind === 'osTerminalLight') {
          const shown = plain.replace(/\r+$/, '').split('\r').at(-1);
          if (shown === 'ready') state.ready = true;
          const answer = /^r(\d+)$/.exec(shown);
          const n = answer ? Number(answer[1]) : null;
          if (state.pending.has(n)) {
            state.timed.push([state.pending.get(n), Date.now() - state.pending.get(n)]);
            state.pending.delete(n);
            state.answered++;
          }
          continue;
        }
        const match = /^(\d+)\r*$/.exec(plain);
        if (!match) continue;
        const number = Number(match[1]);
        if (state.last && number !== state.last + 1) state.breaks.push([Date.now(), state.last, number]);
        state.last = number;
        state.lines++;
      }
    };
    channel.onclose = () => setTimeout(open, 1000);
  };
  if (kind === 'osTerminalLight') {
    state.typer = setInterval(() => {
      if (!state.wanted || !state.ready || state.channel?.readyState !== 'open') return;
      const n = ++state.sent;
      state.pending.set(n, Date.now());
      state.channel.send(encoder.encode(`e${n}\r`));
    }, periodMs);
  }
  open();
};
export const takeRoundTrips = answerMs => {
  const state = window.__combinedLoadTerminal;
  if (!state || state.kind !== 'osTerminalLight') return null;
  const now = Date.now();
  for (const [n, sentAt] of state.pending) {
    if (now - sentAt < answerMs) continue;
    state.pending.delete(n);
    state.timed.push([sentAt, null]);
  }
  return { bytes: state.bytes, sent: state.sent, answered: state.answered, roundTrips: state.timed.splice(0) };
};
const stopTerminal = kind => {
  const state = window.__combinedLoadTerminal;
  if (!state || state.kind !== kind) return;
  state.wanted = false;
  clearInterval(state.typer);
  if (state.channel?.readyState === 'open') {
    state.channel.send(new Uint8Array([3]));   // Ctrl-C
    state.channel.close();
  }
};

export const startFiles = ([size, content, kind = 'osFiles']) => {
  const state = { kind, bytesSent: 0, broken: 0, closed: 0, refused: 0, done: [], wanted: true, channel: null, count: 0 };
  window.__combinedLoadFiles = state;
  const bytesOf = (0, eval)(`(${content})`);
  const again = () => setTimeout(next, 1000);
  const next = () => {
    if (!state.wanted) return;
    const hooks = window.__kvmTestHooks;
    const peer = hooks?._getPeerConnection?.();
    if (!peer || peer.connectionState !== 'connected') return void again();
    const file = ++state.count;
    const bytes = bytesOf(file, size);
    hooks.sendJsonRpc('guestFileDrop', { drop: { files: [{ name: `combined-load-${file}.bin`, size }] } }, answer => {
      if (answer.error && state.wanted) state.refused++;
      if (answer.error || !state.wanted) return void again();
      const transfer = answer.result.transfers[0];
      const channel = peer.createDataChannel(answer.result.channel);
      channel.binaryType = 'arraybuffer';
      state.channel = channel;
      const chunk = 32 * 1024;
      const highWater = 96 * 1024;
      let sent = 0;
      let credit = 0;
      let finished = false;
      let pumping = false;
      const pump = async () => {
        if (pumping) return;
        pumping = true;
        while (state.wanted && !finished && credit > 0 && sent < size && channel.readyState === 'open') {
          if (channel.bufferedAmount > highWater) {
            await new Promise(resolve => setTimeout(resolve, 20));
            continue;
          }
          const n = Math.min(chunk, credit, size - sent);
          const message = new Uint8Array(4 + n);
          new DataView(message.buffer).setUint32(0, transfer, true);
          message.set(bytes.subarray(sent, sent + n), 4);
          channel.send(message);
          sent += n;
          credit -= n;
          state.bytesSent += n;
        }
        pumping = false;
      };
      channel.onopen = () => (state.wanted ? void pump() : channel.close());
      channel.onmessage = event => {
        if (typeof event.data !== 'string') return;
        const message = JSON.parse(event.data);
        if (message.type === 'credit') {
          credit += message.bytes ?? 0;
          void pump();
        } else if (message.type === 'done') {
          finished = true;
          if (state.wanted) state.done.push({ file, status: message.status, path: message.path });
          channel.close();
        }
      };
      channel.onclose = () => {
        if (!finished && state.wanted) {
          state.broken++;
          if (peer.connectionState === 'connected') state.closed++;
        }
        if (state.wanted) setTimeout(next, finished ? 0 : 1000);
        finished = true;
      };
    }, 10_000);
  };
  next();
};
const stopFiles = kind => {
  const state = window.__combinedLoadFiles;
  if (!state || state.kind !== kind) return;
  state.wanted = false;
  if (state.channel?.readyState === 'open') state.channel.close();
};

export function osServicesParts({ page, call, hostExec, host }) {
  const fileTransfer = (name, bytes) => {
    const files = { verified: 0, failed: 0, corrupt: 0, lastFailure: null, checking: null, timer: null };
    const check = () => (files.checking ??= checkOnce().finally(() => { files.checking = null; }));
    const checkOnce = async () => {
      try {
        const done = await page.evaluate(() => window.__combinedLoadFiles?.done.splice(0) ?? []);
        const onHost = done.filter(({ status, path }) => status === 'ok' && path).map(({ path }) => path);
        const printed = onHost.length ? await hostExec(host.checksumsAndRemove(onHost)).catch(() => '') : '';
        for (const { file, status, path } of done) {
          const sum = status === 'ok' && path ? checksumIn(printed, path) : '';
          if (sum === sha256(seededBytes(file, bytes))) {
            files.verified++;
          } else {
            files.failed++;
            if (/^[0-9a-f]{64}$/.test(sum)) files.corrupt++;
            files.lastFailure = `file ${file}, status ${status}, path ${path}, checksum ${sum || 'none'}`;
          }
        }
      } catch {
      }
    };
    return {
      on: async () => {
        Object.assign(files, { verified: 0, failed: 0, corrupt: 0, lastFailure: null });
        await page.evaluate(startFiles, [bytes, String(seededBytes), name]);
        files.timer = setInterval(check, 1000);
      },
      off: async () => {
        clearInterval(files.timer);
        files.timer = null;
        await page.evaluate(stopFiles, name).catch(() => undefined);
        await check();
        await check();
      },
      isOn: () => files.timer !== null,
      works: async on => !on || (await page.evaluate(() => window.__combinedLoadFiles?.bytesSent ?? 0)) >= Math.min(256 * 1024, bytes),
      sample: async () => {
        const sent = await page.evaluate(() => {
          const { bytesSent, broken, closed, refused, count } = window.__combinedLoadFiles ?? {};
          return bytesSent === undefined ? null : { bytesSent, broken, closed, refused, started: count };
        });
        return sent && { ...sent, verified: files.verified, failed: files.failed, corrupt: files.corrupt, lastFailure: files.lastFailure };
      },
    };
  };

  const clipboard = { rounds: 0, wrong: 0, corrupt: 0, ended: [], busy: false, startedAt: 0, timer: null };
  const clipboardRound = async () => {
    if (clipboard.busy) return;
    clipboard.busy = true;
    const text = `combined-load ${Date.now()}`;
    const start = Date.now();
    clipboard.startedAt = start;
    try {
      await call('guestClipboardSet', { text }, 3000);
      const back = await call('guestClipboardGet', {}, 3000);
      if (back.text !== text) {
        clipboard.wrong++;
        clipboard.corrupt++;
      }
      clipboard.ended.push([start, Date.now() - start, back.text === text]);
    } catch {
      clipboard.wrong++;
      clipboard.ended.push([start, Date.now() - start, null]);
    }
    clipboard.rounds++;
    clipboard.busy = false;
  };

  const terminal = (name, typed) => ({
      on: () => page.evaluate(startTerminal, [typed, name, LINE_PERIOD_MS]),
      off: () => page.evaluate(stopTerminal, name).catch(() => undefined),
      isOn: () => page.evaluate(kind => window.__combinedLoadTerminal?.kind === kind && window.__combinedLoadTerminal.wanted === true, name)
        .catch(() => false),
      works: async on => !on || (await page.evaluate(([kind]) => {
        const terminal = window.__combinedLoadTerminal;
        return kind === 'osTerminalLight' ? (terminal?.answered ?? 0) > 0 : (terminal?.lines ?? 0) > 100;
      }, [name])),
      sample: () => (name === 'osTerminalLight' ? page.evaluate(takeRoundTrips, LINE_ANSWER_MS)
        : page.evaluate(() => {
          const terminal = window.__combinedLoadTerminal;
          if (!terminal) return null;
          const { bytes, lines } = terminal;
          return { bytes, lines, breaks: terminal.breaks.splice(0) };
        })),
  });

  return {
    osTerminal: terminal('osTerminal', host.countInTerminal),
    osTerminalLight: terminal('osTerminalLight', host.answerInTerminal),

    osFiles: fileTransfer('osFiles', FILE_BYTES),
    osFilesSmall: fileTransfer('osFilesSmall', SMALL_FILE_BYTES),

    osClipboard: {
      on: async () => {
        Object.assign(clipboard, { rounds: 0, wrong: 0, corrupt: 0, ended: [] });
        clipboard.timer = setInterval(clipboardRound, 1000);
      },
      off: async () => {
        clearInterval(clipboard.timer);
        clipboard.timer = null;
      },
      isOn: () => clipboard.timer !== null,
      works: on => !on || clipboard.rounds > clipboard.wrong,
      sample: () => {
        const { rounds, wrong, corrupt } = clipboard;
        return { rounds, wrong, corrupt, ended: clipboard.ended.splice(0), runningSince: clipboard.busy ? clipboard.startedAt : null };
      },
    },
  };
}
