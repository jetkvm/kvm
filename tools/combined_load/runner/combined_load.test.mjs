import assert from 'node:assert/strict';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { validateList } from './driver.mjs';
import { judge, metricsSummary, readJsonc, report, validateCriteria, validateKnown } from './judge.mjs';
import { parsePrometheusMetrics } from './recorder.mjs';
import { VARIABLES } from './switches.mjs';
import { isPublicInternetIP, tailscaleExitNodeSwitch, verifyHostExitNodeRoute } from './tailscale.mjs';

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
