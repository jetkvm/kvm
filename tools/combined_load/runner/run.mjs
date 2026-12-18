#!/usr/bin/env node
// Usage: node tools/combined_load/runner/run.mjs <bench>
//        [--list=short|exit-node|full] [--without=<var>,...] [--exit-node-url=<url>] [--exit-node-streams=<n>] [--out=<dir>]
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { MICROPHONE_TONE_AMPLITUDE, MICROPHONE_TONE_HZ, toneWav } from './audio.mjs';
import { allOff as turnAllOff, drive, overHttp, until, validateList, withoutVariables } from './driver.mjs';
import { BOARDS, EXIT, changeLine, expand, finishSeconds, judge, readJsonc, readRows, report, secondsNotNormal, toolVersion, validateCriteria, validateKnown } from './judge.mjs';
import { hardwareVideoDecoders, launchBrowser } from './page.mjs';
import { startRecorder, toolLink } from './recorder.mjs';
import { VARIABLES, createSwitches } from './switches.mjs';

function findBenchFile(root, arg) {
  if (fs.existsSync(arg)) return path.resolve(arg);
  const candidate = path.join(root, 'tools', 'benches', arg.endsWith('.env') ? arg : `${arg}.env`);
  if (fs.existsSync(candidate)) return candidate;
  throw new Error(`bench file not found: ${arg} (checked ${candidate})`);
}

function readBench(file) {
  const out = {};
  for (const raw of fs.readFileSync(file, 'utf8').split('\n')) {
    const line = raw.trim();
    if (!line || line.startsWith('#')) continue;
    const eq = line.indexOf('=');
    if (eq === -1) continue;
    const key = line.slice(0, eq).trim();
    const value = line.slice(eq + 1).trim().replace(/^"(.*)"$/, '$1').replace(/^'(.*)'$/, '$1');
    out[key] = value;
  }
  return out;
}

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '..', '..', '..');
const [benchArg, ...options] = process.argv.slice(2);
const args = Object.fromEntries(options.map(a => {
  const [k, ...v] = a.replace(/^--/, '').split('=');
  return [k, v.join('=') || true];
}));
if (!benchArg || benchArg.startsWith('--')) {
  console.error('usage: run.mjs <bench> [--list=<name>] [--without=<variable>,...] [--exit-node-url=<url>] [--exit-node-streams=<n>] [--out=<dir>]');
  process.exit(2);
}

const benchFile = findBenchFile(root, benchArg);
const bench = readBench(benchFile);
const url = bench.JETKVM_URL;
const remoteHost = bench.JETKVM_COMBINED_LOAD_HOST || bench.JETKVM_REMOTE_HOST;
if (!url || !remoteHost) {
  console.error(`${benchFile} must set JETKVM_URL and JETKVM_REMOTE_HOST or JETKVM_COMBINED_LOAD_HOST`);
  process.exit(2);
}
if (new URL(url).protocol === 'https:') {
  console.error(`${benchFile}: use the JetKVM's HTTP address in JETKVM_URL; the lists enable HTTPS themselves`);
  process.exit(2);
}

const board = BOARDS[bench.JETKVM_SKU || 'jetkvm'];
if (!board) {
  console.error(`${benchFile}: JETKVM_SKU must be one of ${Object.keys(BOARDS).join(', ')}`);
  process.exit(2);
}
const lists = readJsonc(path.join(here, '..', 'lists.jsonc'));
const criteria = readJsonc(path.join(here, '..', board, 'criteria.jsonc'));
const known = readJsonc(path.join(here, '..', board, 'known-failures.jsonc'));
for (const list of Object.values(lists)) validateList(list, VARIABLES);
const without = args.without ? String(args.without).split(',') : [];
const unknown = without.find(name => !VARIABLES.includes(name));
if (unknown !== undefined) {
  console.error(`--without: unknown variable "${unknown}"; the variables are ${VARIABLES.join(', ')}`);
  process.exit(2);
}

const tailscale = {
  keyFile: process.env.JETKVM_TAILSCALE_AUTH_KEY_FILE || bench.JETKVM_TAILSCALE_AUTH_KEY_FILE || null,
  controlUrl: process.env.JETKVM_TAILSCALE_CONTROL_URL || bench.JETKVM_TAILSCALE_CONTROL_URL || '',
  headscaleContainer: process.env.JETKVM_TAILSCALE_HEADSCALE_CONTAINER || bench.JETKVM_TAILSCALE_HEADSCALE_CONTAINER || null,
  headscaleUser: process.env.JETKVM_TAILSCALE_HEADSCALE_USER || bench.JETKVM_TAILSCALE_HEADSCALE_USER || 'e2e',
  peerContainer: process.env.JETKVM_TAILSCALE_PEER_CONTAINER || bench.JETKVM_TAILSCALE_PEER_CONTAINER || null,
  switchPage: (process.env.JETKVM_TAILSCALE_SWITCH_PAGE || bench.JETKVM_TAILSCALE_SWITCH_PAGE) === '1',
};
if (!tailscale.keyFile && !tailscale.headscaleContainer) {
  if (!without.includes('tailscale')) {
    console.error('neither JETKVM_TAILSCALE_AUTH_KEY_FILE nor JETKVM_TAILSCALE_HEADSCALE_CONTAINER is set: leaving out tailscale & tailscaleExitNode');
    without.push('tailscale', 'tailscaleExitNode');
  }
}

const names = args.list ? [args.list] : ['short'];
if (names.some(name => !lists[name])) {
  console.error(`lists.jsonc has no list "${args.list}"; it has ${Object.keys(lists).join(', ')}`);
  process.exit(2);
}
const withoutHttps = without.includes('https');
const dropVariables = without.filter(name => name !== 'https');
for (const name of names) {
  lists[name] = withoutVariables(lists[name], dropVariables);
  if (withoutHttps) lists[name] = overHttp(lists[name]);
}
const empty = names.find(name => lists[name].length === 0);
if (empty !== undefined) {
  console.error(`--without=${args.without} leaves no state in the list "${empty}"`);
  process.exit(2);
}
validateCriteria(criteria, VARIABLES);
validateKnown(known, VARIABLES, criteria);
const SETTLE_LOOKS_BACK_MS = 60_000 + 1000 *
  Math.max(0, ...expand(known).map(entry => (entry.tolerateSeconds ?? 0) + (entry.recoverySeconds ?? 0)));

const out = args.out || path.join(root, '.e2e-out', `combined-load-${new Date().toISOString().replace(/[:.]/g, '-')}`);
const tool = toolVersion(root);
const exitNodeUrl = typeof args['exit-node-url'] === 'string'
  ? args['exit-node-url']
  : (process.env.JETKVM_EXIT_NODE_TEST_URL || bench.JETKVM_EXIT_NODE_TEST_URL || null);
const exitNodeStreams = Math.max(1, Number(args['exit-node-streams'] || process.env.JETKVM_EXIT_NODE_STREAMS || 1));

const microphoneTone = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'combined-load-')), 'microphone.wav');
fs.writeFileSync(microphoneTone, toneWav(MICROPHONE_TONE_HZ, 1, MICROPHONE_TONE_AMPLITUDE));
const browser = await launchBrowser(root, { media: { origin: new URL(url).origin, audioFile: microphoneTone } });
const hardware = await hardwareVideoDecoders(browser);
if (hardware.length) {
  console.error(`the tool's browser decodes video in hardware (${hardware.map(decoder => decoder.profile).join(', ')}); ` +
    'combined load needs software video decoding');
  await browser.close();
  process.exit(2);
}
const context = await browser.newContext({ viewport: { width: 1920, height: 1080 }, ignoreHTTPSErrors: true });
const page = await context.newPage();
let created;
try {
  created = await createSwitches({ page, url, remoteHost, tailscale, exitNodeUrl, exitNodeStreams });
} catch (e) {
  console.error(e.message);
  await browser.close();
  process.exit(2);
}
const { switches, host, hostReports, showPage, storedSettings, close } = created;

let leftOn = [];
async function allOff(strict) {
  leftOn = await turnAllOff(switches, VARIABLES, { strict, noVideo: `no video from ${url} after 60 s` });
}

let interrupted = false;
process.on('SIGINT', () => { interrupted = true; });
process.on('SIGTERM', () => { interrupted = true; });

async function run(name) {
  let list = lists[name];
  const directory = path.join(out, name);
  fs.mkdirSync(directory, { recursive: true });
  const recording = path.join(directory, 'recording.jsonl');
  let completed = false;
  let recorder = null;
  console.log(`\nlist ${name}  target ${url}  output ${directory}`);
  try {
    if (list.some(step => step.state.https) && switches.https.available && !(await switches.https.available())) {
      console.log(`HTTPS is not available on this device: running ${name} over HTTP`);
      list = overHttp(list);
    }
    await until(hostReports, 30_000, `${remoteHost} does not report its drives after 30 s`);
    await switches.video.on();
    await until(switches.video.isOn, 60_000, `no video from ${url} after 60 s`);
    const settings = await storedSettings();
    await until(switches.video.isOn, 60_000, `no video from ${url} 60 s after settings were checked`);
    const shown = await showPage();
    const facts = {};
    for (const variable of VARIABLES.filter(v => list.some(step => step.state[v]))) {
      Object.assign(facts, await switches[variable].prepare?.());
    }
    await allOff(true);
    const state = {};
    const link = await toolLink(url);
    recorder = startRecorder(recording, { page, url, switches, state, link });
    recorder.record({ run: { list: name, board, url, remoteHost, host, cores: os.cpus().length, toolInterface: link?.name, tool, settings, ...shown, ...facts } });
    let judged = {};
    const secondsSoFar = pending => {
      if (judged.rows !== recorder.rows.length || judged.startedAt !== pending.startedAt) {
        const recent = recorder.rows.filter((row, index) => index === 0 || row.t >= pending.startedAt - SETTLE_LOOKS_BACK_MS);
        judged = {
          rows: recorder.rows.length,
          startedAt: pending.startedAt,
          seconds: secondsNotNormal([...recent, pending], criteria, known),
        };
      }
      return judged.seconds;
    };
    completed = await drive(list, switches, state, row => {
      console.log(changeLine(row));
      recorder.record(row);
    }, () => interrupted, (change, at) => finishSeconds(criteria, change, at), secondsSoFar);
  } catch (e) {
    console.error(`the run did not take place: ${e.message}`);
  } finally {
    await recorder?.stop();
    await allOff(false);
  }
  if (!recorder || interrupted) return 'not run';
  const rows = readRows(recording);
  const verdict = judge(rows, criteria, known);
  const text = report(verdict, rows[0].t) + (completed ? '' : '\nThe list ended at the failed change.');
  fs.writeFileSync(path.join(directory, 'report.txt'), text + '\n');
  console.log(text);
  return verdict.outcome;
}

const results = {};
try {
  for (const name of names) {
    if (!interrupted) results[name] = await run(name);
  }
} finally {
  await close();
  await browser.close();
}
if (leftOn.length > 0) console.error(`\nLEFT ON  ${leftOn.join(', ')}: the cleanup could not turn this off`);
const all = names.map(name => results[name] ?? 'not run');
const worst = status => all.some(result => EXIT[result] === status);
process.exit(all.includes('not run') ? 2 : worst(1) ? 1 : worst(3) ? 3 : 0);
