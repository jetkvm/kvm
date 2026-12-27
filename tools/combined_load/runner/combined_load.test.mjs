import assert from 'node:assert/strict';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { validateList } from './driver.mjs';
import { judge, metricsSummary, readJsonc, report, validateCriteria, validateKnown } from './judge.mjs';
import { parsePrometheusMetrics } from './recorder.mjs';
import { VARIABLES } from './switches.mjs';
import { isPublicInternetIP, tailscaleExitNodeSwitch, verifyHostExitNodeRoute } from './tailscale.mjs';
import net from 'node:net';
import { H264_ENCODINGS, JPEG_ENCODINGS, connectViewer, vncAuthResponse, vncServer, vncSwitch } from './vnc.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '..');

test('lists, criteria, and known-failures validate against JetKVM variables', () => {
  const lists = readJsonc(path.join(root, 'lists.jsonc'));
  const criteria = readJsonc(path.join(root, 'jetkvm', 'criteria.jsonc'));
  const known = readJsonc(path.join(root, 'jetkvm', 'known-failures.jsonc'));
  for (const [name, list] of Object.entries(lists)) {
    assert.doesNotThrow(() => validateList(list, VARIABLES), `list ${name} should validate`);
  }
  assert.ok(lists['exit-node'].some(step => step.state.tailscaleExitNode), 'exit-node list must enable tailscaleExitNode');
  assert.doesNotThrow(() => validateCriteria(criteria, VARIABLES));
  assert.doesNotThrow(() => validateKnown(known, VARIABLES, criteria));
});

test('parsePrometheusMetrics extracts JetKVM process and Go metrics', () => {
  const parsed = parsePrometheusMetrics([
    '# HELP process_start_time_seconds Start time',
    'process_start_time_seconds 1.79762764579e+09',
    'process_cpu_seconds_total 464.3',
    'process_resident_memory_bytes 1.23424768e+08',
    'go_memstats_heap_alloc_bytes 7.020596e+07',
    'go_goroutines 182',
  ].join('\n'));
  assert.equal(parsed.startTimeSeconds, 1797627645.79);
  assert.equal(parsed.cpuSecondsTotal, 464.3);
  assert.equal(parsed.residentMemoryBytes, 123424768);
  assert.equal(parsed.heapAllocBytes, 70205960);
  assert.equal(parsed.goroutines, 182);
});

test('judge and metricsSummary score exitNodeBytesPerSecond and detect restarts', () => {
  const criteria = readJsonc(path.join(root, 'jetkvm', 'criteria.jsonc'));
  const t0 = 1_700_000_000_000;
  const rows = [
    { t: t0, run: { list: 'exit-node', board: 'jetkvm', host: 'macOS', cores: 4 } },
    ...[0, 1, 2, 3, 4].map(i => ({
      t: t0 + (i + 1) * 1000,
      state: { video: true, tailscale: true, tailscaleExitNode: true, hid: true },
      device: { startTimeSeconds: 1000, cpuSecondsTotal: 10 + i * 0.5, residentMemoryBytes: 100 * 1024 * 1024 },
      browser: {
        connectionState: 'connected',
        peer: '1.1',
        video: {
          ssrc: 1, id: 'v1', frameHeight: 1080,
          framesDecoded: 60 * (i + 1),
          timestamp: t0 + (i + 1) * 1000,
          totalFreezesDuration: 0, totalPausesDuration: 0,
          qpSum: 60 * (i + 1) * 20,
        },
      },
      loads: {
        tailscale: { running: true, onTailnet: true },
        tailscaleExitNode: { enabled: true, approved: true, bytes: (i + 1) * 4_000_000, at: t0 + (i + 1) * 1000 },
        hid: { keys: [[4, t0 + (i + 1) * 1000 - 10, 12]], sends: [], moves: [], reports: [] },
      },
    })),
  ];
  const verdict = judge(rows, criteria, []);
  assert.equal(verdict.outcome, 'pass');
  const speed = verdict.speeds.find(s => s.measure === 'exitNodeBytesPerSecond');
  assert.ok(speed, 'exitNodeBytesPerSecond speed should be recorded');
  assert.equal(Math.round(speed.median), 4_000_000);
  const sum = metricsSummary(rows.slice(1));
  assert.equal(sum.length, 1);
  assert.equal(Math.round(sum[0].exitNodeMedianMbps), 32);
  assert.equal(Math.round(sum[0].fpsMedian), 60);
  assert.equal(sum[0].keyP95Ms, 12);
  const text = report(verdict, t0);
  assert.match(text, /exitNodeBytesPerSecond/);
  assert.match(text, /METRICS/);
});

test('the time to the first MQTT status is measured on a KVM, and starts again when the app restarts', () => {
  const t0 = 1_800_000_000_000;
  const connectedAt = t0 + 5_000;
  const restartedAt = t0 + 60_000;
  const failuresOf = (clockAhead, statusAt, reconnectedAt = restartedAt + 2000, betweenConnections = null) => {
    const samples = Array.from({ length: 100 }, (_, i) => {
      const t = t0 + (i + 1) * 1000;
      return {
        t, state: { mqtt: true },
        device: t >= restartedAt && t < restartedAt + 5000 ? { isSetup: true }
          : { startTimeSeconds: (t < restartedAt ? t0 - 600_000 : restartedAt) / 1000 + clockAhead },
        browser: { connectionState: 'connected' },
        loads: { mqtt: {
          since: connectedAt, at: t, statusAt: statusAt(t),
          connectedAt: t < restartedAt ? connectedAt : t < reconnectedAt ? betweenConnections : reconnectedAt,
        } },
      };
    });
    const rows = [{ t: t0, run: { list: 'mqtt', board: 'jetkvm', host: 'Linux', cores: 4 } }, ...samples];
    const criteria = {
      breakage: [{ while: { mqtt: true }, measure: 'mqttFirstStatusSeconds', max: 20 }],
      usability: [], changes: [],
    };
    return judge(rows, criteria, []).failures.map(one => one.measure);
  };

  for (const clockAhead of [0, -3600, 3600]) {
    assert.deepEqual(failuresOf(clockAhead, t => (t < restartedAt + 3000 ? connectedAt + 2000 : restartedAt + 3000)), []);
    assert.deepEqual(failuresOf(clockAhead, () => connectedAt + 2000), ['mqttFirstStatusSeconds']);
    const oldStatus = t => (t < restartedAt ? connectedAt + 2000 : restartedAt - 500);
    assert.deepEqual(failuresOf(clockAhead, oldStatus), ['mqttFirstStatusSeconds']);
    assert.deepEqual(failuresOf(clockAhead, oldStatus, Infinity), ['mqttFirstStatusSeconds']);
    assert.deepEqual(failuresOf(clockAhead, oldStatus, Infinity, connectedAt), ['mqttFirstStatusSeconds']);
  }
});

test('tailscaleExitNodeSwitch refuses unrouted host downloads when peerContainer is unset', async () => {
  const sw = tailscaleExitNodeSwitch({
    rpc: async method => {
      if (method === 'getTailscaleStatus') return { exitNode: { enabled: true, approved: true } };
      return {};
    },
    getAddress: () => '100.64.0.10',
    streamUrl: () => 'https://example.invalid/stream',
    peerContainer: null,
    verifyHostRoute: async address => {
      throw new Error(`host tailscale is not using exit node ${address}`);
    },
  });
  await assert.rejects(() => sw.on(), /not using exit node 100\.64\.0\.10/);
});

test('verifyHostExitNodeRoute rejects private LAN stream URLs and requires matching ExitNodeStatus', async () => {
  assert.equal(isPublicInternetIP('192.168.1.10'), false);
  assert.equal(isPublicInternetIP('100.64.0.10'), false);
  assert.equal(isPublicInternetIP('127.0.0.1'), false);
  assert.equal(isPublicInternetIP('fd7a:115c:a1e0::1'), false);
  assert.equal(isPublicInternetIP('1.1.1.1'), true);
  assert.equal(isPublicInternetIP('2606:4700:4700::1111'), true);

  await assert.rejects(
    () => verifyHostExitNodeRoute('100.64.0.10', 'http://192.168.1.25:8080/stream', {
      runFn: async () => ({ stdout: JSON.stringify({ ExitNodeStatus: { Online: true, TailscaleIPs: ['100.64.0.10'] } }) }),
    }),
    /public internet stream URL/,
  );

  await assert.doesNotReject(
    () => verifyHostExitNodeRoute('100.64.0.10', 'https://1.1.1.1/stream', {
      runFn: async () => ({ stdout: JSON.stringify({ ExitNodeStatus: { Online: true, TailscaleIPs: ['100.64.0.10'] } }) }),
    }),
  );
});

test('vncAuthResponse matches DES from OpenSSL', () => {
  const challenge = Buffer.from([...Array(16).keys()]);
  assert.equal(vncAuthResponse('jetkvm12', challenge).toString('hex'), '03eb11783ba0641166b38f23538cda70');
  assert.equal(vncAuthResponse('abc', challenge).toString('hex'), '9c22b4f2088c3465a1562c4b9d6edb04');
});

test('the VNC viewer counts pictures, follows a size change, and stops on an unknown encoding', async t => {
  const jpeg = Buffer.concat([Buffer.from([0xff, 0xd8]), Buffer.alloc(20_000, 0x55)]);
  const rect = (width, height, encoding, body = Buffer.alloc(0)) => {
    const head = Buffer.alloc(12);
    head.writeUInt16BE(width, 4);
    head.writeUInt16BE(height, 6);
    head.writeInt32BE(encoding, 8);
    return Buffer.concat([head, body]);
  };
  const update = (...rects) => Buffer.concat([Buffer.from([0, 0, 0, rects.length]), ...rects]);
  const requests = [];
  let encodings = null;
  const server = net.createServer(async socket => {
    const chunks = [];
    socket.on('data', chunk => chunks.push(chunk));
    socket.on('error', () => undefined);
    const take = async count => {
      for (;;) {
        const all = Buffer.concat(chunks);
        if (all.length >= count) {
          chunks.length = 0;
          chunks.push(all.subarray(count));
          return all.subarray(0, count);
        }
        await new Promise(resolve => setTimeout(resolve, 5));
      }
    };
    socket.write('RFB 003.008\n');
    await take(12);
    socket.write(Buffer.from([1, 2]));
    await take(1);
    const challenge = Buffer.alloc(16, 7);
    socket.write(challenge);
    const ok = (await take(16)).equals(vncAuthResponse('secret', challenge));
    socket.write(Buffer.from([0, 0, 0, ok ? 0 : 1]));
    await take(1);
    const init = Buffer.alloc(24);
    init.writeUInt16BE(640, 0);
    init.writeUInt16BE(480, 2);
    socket.write(init);
    const head = await take(4);
    encodings = [...Array(head.readUInt16BE(2)).keys()].map(() => 0);
    const list = await take(4 * encodings.length);
    encodings = encodings.map((_, index) => list.readInt32BE(4 * index));
    const nextRequest = async () => requests.push([...(await take(10))]);

    await nextRequest();
    const length = Buffer.from([0x90, 0x80 | (jpeg.length & 0x7f), 0x80 | ((jpeg.length >> 7) & 0x7f), jpeg.length >> 14]);
    socket.write(update(rect(640, 480, 7, Buffer.concat([length, jpeg]))));
    await nextRequest();
    socket.write(update(rect(800, 600, -223)));
    await nextRequest();
    const h264 = Buffer.alloc(8 + 300);
    h264.writeUInt32BE(300, 0);
    socket.write(update(rect(800, 600, 50, h264), rect(800, 600, 50, h264)));
    await nextRequest();
    socket.write(update(rect(800, 600, 16)));
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());

  const viewer = await connectViewer({ host: '127.0.0.1', port: server.address().port, password: 'secret', encodings: H264_ENCODINGS });
  const end = Date.now() + 3000;
  while (viewer.stats().connected && Date.now() < end) await new Promise(resolve => setTimeout(resolve, 10));
  const stats = viewer.stats();
  await viewer.close();

  assert.deepEqual(encodings, H264_ENCODINGS);
  assert.equal(stats.frames, 3, 'one JPEG picture and two H.264 pictures');
  assert.equal(stats.bytes, jpeg.length + 600);
  assert.equal(stats.encoding, 'h264');
  assert.deepEqual([stats.width, stats.height], [800, 600]);
  assert.match(stats.error, /unexpected VNC encoding 16/);
  assert.deepEqual(requests.map(request => request[1]), [0, 1, 0, 1], 'a full request follows the size change');
  assert.deepEqual(requests[2].slice(6), [800 >> 8, 800 & 0xff, 600 >> 8, 600 & 0xff]);
});

test('the VNC switches share one server setup and put the settings back', async () => {
  const calls = [];
  let state = { enabled: false, vncPassword: false, port: 5900 };
  const rpc = async (method, params = {}) => {
    calls.push([method, params]);
    if (method === 'setVNCEnabled') state = { ...state, enabled: params.enabled };
    if (method === 'setVNCPassword') state = { ...state, vncPassword: params.password !== '' };
    return state;
  };
  const connected = [];
  const connect = async options => {
    connected.push(options);
    return { stats: () => ({ connected: true, frames: 3, encoding: 'jpeg', error: null }), close: async () => undefined };
  };
  const server = vncServer({ rpc });
  const jpeg = vncSwitch({ server, address: () => '192.0.2.1', encodings: JPEG_ENCODINGS, expects: ['jpeg'], connect });
  const h264 = vncSwitch({ server, address: () => '192.0.2.1', encodings: H264_ENCODINGS, expects: ['h264'], connect });

  await jpeg.on();
  await h264.on();
  assert.equal(calls.filter(([method]) => method === 'setVNCEnabled').length, 1, 'the second viewer does not set the server up again');
  assert.equal(connected[0].password, connected[1].password);
  assert.match(connected[0].password, /^[\x21-\x7e]{8}$/);
  assert.notEqual(connected[0].password, vncServer({ rpc }).password, 'each run makes its own password');
  assert.equal(jpeg.works(true), true);
  assert.match(h264.works(true), /got jpeg, not h264/);

  await jpeg.off();
  assert.deepEqual(state, { enabled: true, vncPassword: true, port: 5900 }, 'the server stays on for the other viewer');
  await h264.off();
  assert.deepEqual(state, { enabled: false, vncPassword: false, port: 5900 });

  state = { enabled: true, vncPassword: true, port: 5900 };
  await assert.rejects(jpeg.on(), /already has a VNC password/);
  assert.deepEqual(state, { enabled: true, vncPassword: true, port: 5900 }, 'a password of the user is not replaced');
});

test('a VNC setup that fails takes its password back, and a put-back that fails is made again', async () => {
  let state = { enabled: false, vncPassword: false, port: 5900 };
  let fail = 'setVNCEnabled';
  const rpc = async (method, params = {}) => {
    if (method === fail && (method !== 'setVNCPassword' || params.password === '')) {
      fail = null;
      throw new Error(`${method} did not answer`);
    }
    if (method === 'setVNCEnabled') state = { ...state, enabled: params.enabled };
    if (method === 'setVNCPassword') state = { ...state, vncPassword: params.password !== '' };
    return state;
  };
  const connect = async () => ({ stats: () => ({ connected: true, frames: 1, encoding: 'jpeg', error: null }), close: async () => undefined });
  const viewer = vncSwitch({ server: vncServer({ rpc }), address: () => '192.0.2.1', encodings: JPEG_ENCODINGS, connect });

  await assert.rejects(viewer.on(), /setVNCEnabled did not answer/);
  assert.deepEqual(state, { enabled: false, vncPassword: false, port: 5900 }, 'the password of the failed setup is gone');

  await viewer.on();
  assert.deepEqual(state, { enabled: true, vncPassword: true, port: 5900 });
  fail = 'setVNCPassword';
  await assert.rejects(viewer.off(), /setVNCPassword did not answer/);
  assert.deepEqual(state, { enabled: false, vncPassword: true, port: 5900 }, 'VNC is off again although the password stayed');
  await viewer.off();
  assert.deepEqual(state, { enabled: false, vncPassword: false, port: 5900 }, 'the second off finishes the put-back');
});

test('a VNC setup that fails takes its password back when VNC cannot start again', async () => {
  let state = { enabled: true, vncPassword: false, port: 5900 };
  const rpc = async (method, params = {}) => {
    if (method === 'setVNCEnabled' && params.enabled) throw new Error('the port is in use');
    if (method === 'setVNCPassword') state = { ...state, vncPassword: params.password !== '' };
    return state;
  };
  const viewer = vncSwitch({ server: vncServer({ rpc }), address: () => '192.0.2.1', encodings: JPEG_ENCODINGS, connect: async () => assert.fail('no viewer without a server') });

  await assert.rejects(viewer.on(), /the port is in use/);
  assert.equal(state.vncPassword, false);
});

test('off takes the password back when the VNC setup and its put-back both failed', async () => {
  let state = { enabled: false, vncPassword: false, port: 5900 };
  let down = false;
  const rpc = async (method, params = {}) => {
    if (method === 'setVNCEnabled' && params.enabled) down = true;
    if (down && method !== 'getVNCState') throw new Error(`${method} did not answer`);
    if (method === 'setVNCEnabled') state = { ...state, enabled: params.enabled };
    if (method === 'setVNCPassword') state = { ...state, vncPassword: params.password !== '' };
    return state;
  };
  const viewer = vncSwitch({ server: vncServer({ rpc }), address: () => '192.0.2.1', encodings: JPEG_ENCODINGS, connect: async () => assert.fail('no viewer without a server') });

  await assert.rejects(viewer.on(), /setVNCEnabled did not answer/);
  assert.equal(state.vncPassword, true, 'the put-back failed too');
  down = false;
  await viewer.off();
  assert.deepEqual(state, { enabled: false, vncPassword: false, port: 5900 });
});
