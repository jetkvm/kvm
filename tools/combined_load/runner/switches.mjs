import { execFile, execFileSync, spawn } from 'node:child_process';
import dgram from 'node:dgram';
import fs from 'node:fs';
import http from 'node:http';
import https from 'node:https';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { promisify } from 'node:util';
import { beepClock, hearScript, levelBetween, pageSound } from './audio.mjs';
import { blockChecksums, imageBytes } from './content.mjs';
import { sleep, until } from './driver.mjs';
import { keyAnswers, moveHand, parseReport, watchKeyStates } from './hid_times.mjs';
import { HID_KEYS, hostFor, quote } from './hosts.mjs';
import { httpsCalls, httpsSwitch } from './https.mjs';
import { KEY_PERIOD_MS } from './judge.mjs';
import { mqttSwitch } from './mqtt.mjs';
import { osServicesParts } from './os_services.mjs';
import { packetLossSwitch } from './packet_loss.mjs';
import { pageCall, pageRpc, trustCertificateOf } from './page.mjs';
import { setDefaults } from './settings.mjs';
import { SOCKET_EVENTS, firstFrame, peerConnections, signalingSockets, takeoverSwitch } from './takeover.mjs';
import { tailscaleExitNodeSwitch, tailscaleSwitch } from './tailscale.mjs';
import { H264_ENCODINGS, JPEG_ENCODINGS, vncServer, vncSwitch } from './vnc.mjs';

export const VARIABLES = [
  'https', 'video', 'tailscale', 'tailscaleExitNode', 'mqtt', 'vnc', 'vncH264',
  'osServices', 'osVideo', 'osTerminal', 'osTerminalLight', 'osFiles', 'osFilesSmall', 'osClipboard',
  'hid', 'slowKeys', 'qualityChange', 'audio', 'microphone', 'camera', 'noisePicture',
  'httpMountCdrom', 'httpMountDisk', 'httpsMountDisk', 'upload',
  'usbEmulation', 'packetLoss', 'takeover',
];
export const MOUNTS = ['httpMountCdrom', 'httpMountDisk', 'httpsMountDisk'];

const IMAGE = imageBytes(1, 8);
const IMAGE_SUMS = blockChecksums(IMAGE);
const TARGET_PAGE = new URL('../target_page.html', import.meta.url);
const STREAM_CHUNK = Buffer.alloc(64 * 1024, 0x5a);

function selfSignedCert(urlHost) {
  const host = urlHost.replace(/^\[(.*)\]$/, '$1');
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'combined-load-tls-'));
  const keyFile = path.join(dir, 'server.key');
  const certFile = path.join(dir, 'server.pem');
  try {
    execFileSync('openssl', [
      'req', '-new', '-x509', '-noenc', '-days', '2',
      '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:P-256',
      '-keyout', keyFile, '-out', certFile, '-subj', `/CN=${host}`,
      '-addext', `subjectAltName=${net.isIP(host) ? 'IP' : 'DNS'}:${host}`,
    ], { stdio: ['ignore', 'ignore', 'pipe'] });
    return { key: fs.readFileSync(keyFile, 'utf8'), cert: fs.readFileSync(certFile, 'utf8') };
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

export function serve(address) {
  const served = {
    pageReport: null, pageSound: false, pageNoise: false,
    pageCamera: false, pageMicrophone: false, onPageReport: null,
  };
  const page = fs.readFileSync(TARGET_PAGE);
  const soundWish = () => JSON.stringify({
    sound: served.pageSound, noise: served.pageNoise,
    camera: served.pageCamera, microphone: served.pageMicrophone,
  });
  const waiting = new Set();
  const wantSound = on => {
    served.pageSound = Boolean(on);
    for (const answer of [...waiting]) answer();
  };

  const handle = (request, response) => {
    const { pathname, searchParams } = new URL(request.url, 'http://localhost');
    if (pathname === '/target-page') {
      response.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' });
      response.end(page);
      return;
    }
    if (pathname === '/target-page/report' && request.method === 'POST') {
      let body = '';
      request.setEncoding('utf8');
      request.on('data', chunk => { body += chunk; });
      request.on('end', () => {
        try {
          served.pageReport = { ...JSON.parse(body), at: Date.now() };
          served.onPageReport?.(served.pageReport);
          response.writeHead(200, { 'Content-Type': 'application/json' }).end(soundWish());
        } catch {
          response.writeHead(400).end();
        }
      });
      return;
    }
    if (pathname === '/target-page/sound') {
      const answer = () => {
        clearTimeout(timer);
        waiting.delete(answer);
        if (!response.writableEnded) response.writeHead(200, { 'Content-Type': 'application/json' }).end(soundWish());
      };
      const timer = setTimeout(answer, 10_000);
      waiting.add(answer);
      response.on('close', () => {
        clearTimeout(timer);
        waiting.delete(answer);
      });
      if (searchParams.get('wanted') !== String(served.pageSound)) answer();
      return;
    }
    if (pathname === '/exit-node-stream') {
      const limit = Number(searchParams.get('bytes') || 0);
      response.writeHead(200, {
        'Content-Type': 'application/octet-stream',
        'Cache-Control': 'no-store',
        ...(limit > 0 ? { 'Content-Length': limit } : {}),
      });
      let sent = 0;
      let closed = false;
      request.on('close', () => { closed = true; });
      const pump = () => {
        while (!closed && !response.writableEnded) {
          const chunk = limit > 0 ? STREAM_CHUNK.subarray(0, Math.min(STREAM_CHUNK.length, limit - sent)) : STREAM_CHUNK;
          if (chunk.length === 0) {
            response.end();
            return;
          }
          sent += chunk.length;
          if (!response.write(chunk)) {
            response.once('drain', pump);
            return;
          }
        }
      };
      pump();
      return;
    }
    const range = /^bytes=(\d+)-(\d*)$/.exec(request.headers.range ?? '');
    const first = range ? Number(range[1]) : 0;
    const last = range?.[2] ? Math.min(Number(range[2]), IMAGE.length - 1) : IMAGE.length - 1;
    if (first > last) {
      response.writeHead(416, { 'Content-Range': `bytes */${IMAGE.length}` }).end();
      return;
    }
    response.writeHead(range ? 206 : 200, {
      'Content-Type': 'application/octet-stream', 'Accept-Ranges': 'bytes', 'Content-Length': last - first + 1,
      ...(range ? { 'Content-Range': `bytes ${first}-${last}/${IMAGE.length}` } : {}),
    });
    response.end(request.method === 'HEAD' ? undefined : IMAGE.subarray(first, last + 1));
  };

  const server = http.createServer(handle);
  let secure = null;
  const secureServer = () => new Promise((resolve, reject) => {
    const addresses = () => {
      const base = `https://${address}:${secure.address().port}`;
      return { base, url: `${base}/combined-load.iso` };
    };
    if (secure) return resolve(addresses());
    secure = https.createServer(selfSignedCert(address), handle);
    secure.once('error', reject);
    secure.listen(0, () => resolve(addresses()));
  });

  return new Promise(resolve => server.listen(0, () => {
    const base = `http://${address}:${server.address().port}`;
    resolve({
      base,
      url: `${base}/combined-load.iso`,
      streamUrl: `${base}/exit-node-stream`,
      port: server.address().port,
      served,
      wantSound,
      secure: secureServer,
      close: () => {
        for (const answer of [...waiting]) answer();
        for (const one of [server, secure]) {
          one?.closeAllConnections();
          one?.close();
        }
      },
    });
  }));
}

export function addressTowards(host) {
  return new Promise((resolve, reject) => {
    const socket = dgram.createSocket('udp4');
    socket.once('error', reject);
    socket.connect(9, host, () => {
      const { address } = socket.address();
      socket.close();
      resolve(address);
    });
  });
}

export const SSH_OPTIONS = [
  '-o', 'UserKnownHostsFile=/dev/null', '-o', 'StrictHostKeyChecking=no', '-o', 'LogLevel=ERROR',
  '-o', 'BatchMode=yes', '-o', 'ConnectTimeout=30', '-o', 'ServerAliveInterval=5', '-o', 'ServerAliveCountMax=3',
];

const KEY_HOLD_MS = 500;
const QUALITY_MEDIUM = 0.5;
const QUALITY_STANDING = 1;
const NOISE_COVERS = { width: 0.95, height: 0.85 };
export function noisePictureOn(report) {
  if (!report) return null;
  const { noise, width, height, screenWidth, screenHeight } = report;
  if (noise !== true) return false;
  return width >= NOISE_COVERS.width * screenWidth && height >= NOISE_COVERS.height * screenHeight ? true : null;
}
const USB_OFF_MS = 2000;
export const SLOW_KEY_PERIOD_MS = 1500;
const MOVES_PER_SECOND = 30;
const MOVE_PERIOD_MS = 1000 / MOVES_PER_SECOND;
const HAND_MOVES_MS = 1000;
const HAND_RESTS_MS = 1000;
const MOUSE_PLACES = { first: 4000, step: 24, count: 1000 };
const MOUSE_Y = 16000;

const UPLOAD_BYTES = 256 * 1024 * 1024;
const UPLOAD_PREFIX = 'combined-load-';
const WATCH_BEHIND_MS = 3000;
const WATCH_GONE_MS = 30_000;
const AUDIO_HEARD_LEVEL = 0.001;
const CAMERA_WORKS_FPS = 5;
const MICROPHONE_WORKS_LEVEL = 0.02;

export function mediumOnHost(watch, type, remoteHost) {
  const silentMs = Date.now() - watch.at;
  if (watch.ended || silentMs >= WATCH_GONE_MS) throw new Error(`${remoteHost} does not report the JetKVM's drives`);
  if (silentMs >= WATCH_BEHIND_MS) return null;
  return watch.medium !== null && watch.medium.type === type;
}

export async function createSwitches({
  page,
  url,
  remoteHost,
  tailscale = {},
  exitNodeUrl = null,
  exitNodeStreams = 1,
}) {
  const image = await serve(await addressTowards(new URL(url).hostname));
  const run = promisify(execFile);
  const onHost = command => [...SSH_OPTIONS, remoteHost, `sh -c ${quote(command)}`];
  const hostExec = async (command, timeoutMs = 30_000) => {
    try {
      return (await run('ssh', onHost(command), { timeout: timeoutMs })).stdout;
    } catch (e) {
      throw new Error(`${remoteHost}: ${e.stderr?.trim() || e.message}`);
    }
  };
  const host = hostFor(await hostExec('uname -s'));

  const pageAddress = await addressTowards(remoteHost.split('@').pop()).catch(() => new URL(image.base).hostname);
  const pageUrl = `http://${pageAddress}:${image.port}/target-page`;
  const pageShown = () => {
    const report = image.served.pageReport;
    return report && Date.now() - report.at < 3000 && report.framesPerSecond > 0 ? report : null;
  };
  const showPage = async () => {
    let report = pageShown();
    if (!report) {
      await hostExec(host.openPage(pageUrl), 60_000);
      image.served.pageReport = null;
      await until(() => (report = pageShown())?.seconds >= 2, 30_000,
        `${remoteHost} does not show the target page ${pageUrl} 30 s after its browser started`);
    }
    const { width, height, pictureWidth, pictureHeight, framesPerSecond, audioOutput } = report;
    if (width < pictureWidth || height < pictureHeight) {
      throw new Error(`the window of the target page is ${width}x${height} on ${remoteHost}, and its moving part is ${pictureWidth}x${pictureHeight}`);
    }
    return { targetPage: { width, height, framesPerSecond, audioOutput } };
  };

  const pageNow = () => {
    const report = image.served.pageReport;
    return report && Date.now() - report.at < 3000 ? report : null;
  };
  const sound = pageSound({ want: image.wantSound, playing: () => pageNow()?.sound ?? null });

  const rpc = pageRpc(page);
  let secure = false;
  const httpsUrl = Object.assign(new URL(url), { protocol: 'https:', port: '' }).href;
  const deviceUrl = () => (secure ? httpsUrl : url);
  await page.addInitScript(watchKeyStates, KEY_HOLD_MS);
  await page.addInitScript(() => {
    const open = navigator.mediaDevices?.getUserMedia?.bind(navigator.mediaDevices);
    if (!open) return;
    navigator.mediaDevices.getUserMedia = constraints => open(constraints?.audio ? {
      ...constraints,
      audio: {
        ...(typeof constraints.audio === 'object' ? constraints.audio : {}),
        echoCancellation: false, noiseSuppression: false, autoGainControl: false,
      },
    } : constraints);
  });

  let cdrom = null;
  let cdromAt = 0;
  let watchEnded = false;
  let readAt = 0;
  let mounted = null;
  let pending = '';
  const watch = spawn('ssh', onHost(host.watchMedia), { stdio: ['ignore', 'pipe', 'ignore'] });
  watch.stdout.setEncoding('utf8');
  watch.stdout.on('data', chunk => {
    const lines = (pending + chunk).split('\n');
    pending = lines.pop();
    for (const line of lines) {
      const fields = line.trim().split(/\s+/);
      const now = fields[0] === 'none' ? null : host.medium(fields);
      if (now && cdrom && now.bytesRead > cdrom.bytesRead) readAt = Date.now();
      cdrom = now;
      cdromAt = Date.now();
    }
  });
  watch.on('close', () => { watchEnded = true; });
  const hostReports = () => cdromAt > 0 && !watchEnded;

  const newKeys = () => ({ sent: 0, received: 0, unanswered: 0, latencyMaxMs: null, tickLagMaxMs: null, mouseSent: 0, mouseReceived: 0 });
  const keys = newKeys();
  const sends = [];
  const keySends = [];
  const moveSends = [];
  const reports = [];
  const keep = (list, item) => {
    list.push(item);
    if (list.length > 5000) list.splice(0, list.length - 5000);
  };
  let keyWatch = null;
  let keyWatchAt = 0;
  let keyReceivedAt = 0;
  let keyTimer = null;
  let tickAt = 0;
  let pressing = false;
  let answers = keyAnswers();

  const watchKeys = () => {
    let keyPending = '';
    keyWatch = spawn('ssh', onHost(host.watchKeys), { stdio: ['ignore', 'pipe', 'ignore'] });
    keyWatch.stdout.setEncoding('utf8');
    keyWatch.stdout.on('data', chunk => {
      const lines = (keyPending + chunk).split('\n');
      keyPending = lines.pop();
      const at = Date.now();
      for (const line of lines) {
        const report = parseReport(line, at);
        if (!report) continue;
        keyWatchAt = at;
        const [what] = report;
        if (what === '.') continue;
        keep(reports, report);
        if (what.startsWith('p')) {
          keys.received++;
          keyReceivedAt = at;
        } else if (what.startsWith('m')) {
          keys.mouseReceived++;
        }
      }
    });
  };
  const startMouse = () => page.evaluate(moveHand, [MOVE_PERIOD_MS, HAND_MOVES_MS, HAND_RESTS_MS, MOUSE_PLACES, MOUSE_Y]);
  const click = (usage, takeMoves) => page.evaluate(([u, take]) => {
    const at = u === null ? null : window.__combinedLoadKeys.press(u);
    return { at, states: window.__combinedLoadKeyStates?.splice(0) ?? [], moved: (take && window.__combinedLoadMouse?.take()) || [] };
  }, [usage, takeMoves]).catch(() => ({ at: null, states: [], moved: [] }));
  const releaseKeys = () => page.evaluate(() => window.__combinedLoadKeys?.releaseAll()).catch(() => undefined);

  const slow = { timer: null, answers: keyAnswers(), clickedAt: 0, ticking: false, sent: 0, unanswered: 0, latencyMaxMs: null, answered: 0, judged: [] };
  const toAnswers = states => {
    answers.states(states);
    slow.answers.states(states);
  };
  const judgeKeys = now => {
    for (const key of answers.judge(now)) {
      keep(keySends, key);
      if (key[2] === null) keys.unanswered++;
      else keys.latencyMaxMs = Math.max(keys.latencyMaxMs ?? 0, key[2]);
    }
  };
  const judgeSlowKeys = now => {
    for (const key of slow.answers.judge(now)) {
      keep(slow.judged, key);
      const latencyMs = key[2];
      if (latencyMs === null) slow.unanswered++;
      else {
        slow.answered++;
        slow.latencyMaxMs = Math.max(slow.latencyMaxMs ?? 0, latencyMs);
      }
    }
  };
  const slowTick = async () => {
    if (slow.ticking) return;
    slow.ticking = true;
    const due = Date.now() - slow.clickedAt >= SLOW_KEY_PERIOD_MS - KEY_PERIOD_MS / 2;
    const usage = due ? HID_KEYS[slow.sent % HID_KEYS.length].usage : null;
    if (due) {
      slow.clickedAt = Date.now();
      slow.sent++;
    }
    const { at, states } = await click(usage, false);
    slow.ticking = false;
    if (due) slow.answers.send(usage, at ?? slow.clickedAt);
    toAnswers(states);
    judgeSlowKeys(Date.now());
  };
  const keyTick = async () => {
    const lag = Date.now() - tickAt - KEY_PERIOD_MS;
    if (tickAt) keys.tickLagMaxMs = Math.max(keys.tickLagMaxMs ?? 0, lag);
    tickAt = Date.now();
    if (pressing) return;
    pressing = true;
    const { usage } = HID_KEYS[keys.sent % HID_KEYS.length];
    keys.sent++;
    keep(sends, [usage, tickAt]);
    const { at, states, moved } = await click(usage, true);
    pressing = false;
    answers.send(usage, at ?? tickAt);
    toAnswers(states);
    judgeKeys(Date.now());
    keys.mouseSent += moved.length;
    for (const move of moved) keep(moveSends, move);
  };

  let upload = null;
  const removeUploads = async () => {
    const list = () => rpc('listStorageFiles');
    const noCard = error => { if (/storage unavailable/.test(error.message)) return { files: [] }; throw error; };
    const { files } = await list().catch(list).catch(list).catch(noCard);
    for (const { filename } of files.filter(file => file.filename.startsWith(UPLOAD_PREFIX))) {
      await rpc('deleteStorageFile', { filename }).catch(() => undefined);
    }
  };

  const videoCounts = () => page.evaluate(async () => {
    const pc = window.__kvmTestHooks?._getPeerConnection?.();
    let counts = null;
    (await pc?.getStats())?.forEach(report => {
      if (report.type === 'inbound-rtp' && report.kind === 'video') {
        counts = { framesDecoded: report.framesDecoded, packetsLost: report.packetsLost, nackCount: report.nackCount };
      }
    });
    return counts;
  }).catch(() => null);
  const framesDecoded = async () => (await videoCounts())?.framesDecoded ?? null;
  let frameHistory = [];

  const switches = {
    video: {
      on: () => page.goto(deviceUrl(), { waitUntil: 'domcontentloaded' }),
      off: () => page.goto('about:blank'),
      isOn: () => page.evaluate(() => Boolean(window.__kvmTestHooks?.isWebRTCConnected?.() &&
        window.__kvmTestHooks?.isVideoStreamActive?.())).catch(() => false),
      works: async on => {
        if (!on) return true;
        const frames = await framesDecoded();
        const now = Date.now();
        frameHistory = frameHistory.filter(entry => now - entry.t < 1300);
        const before = frameHistory.find(entry => now - entry.t >= 1000);
        frameHistory.push({ t: now, frames });
        if (frames === null || before === undefined || before.frames === null) return 'the browser has no count of decoded frames for the last second';
        const rate = (frames - before.frames) / ((now - before.t) / 1000);
        return rate >= 25 || `the browser decoded ${rate.toFixed(0)} frames in the last second, and 25 make it work`;
      },
    },

    osServices: {
      on: async () => {
        await rpc('setOsServicesSettings', { settings: { video_enabled: false, terminal_enabled: true, files_enabled: true, clipboard_enabled: true } });
        await hostExec(host.startSender);
      },
      off: () => hostExec(host.stopSender),
      isOn: async () => (await rpc('getVideoState')).osServices?.connected === true,
      works: async on => {
        if (!on) return true;
        const state = await rpc('getVideoState');
        return state.guestTerminal === true && state.guestFile?.receive === true;
      },
    },

    osVideo: {
      on: async () => {
        await rpc('setOsServicesSettings', { settings: { video_enabled: false } });
        await rpc('setOsServicesSettings', { settings: { video_enabled: true } });
      },
      off: () => rpc('setOsServicesSettings', { settings: { video_enabled: false } }),
      isOn: async () => (await rpc('getOsServicesSettings')).video_enabled === true,
      works: () => switches.video.works(true),
    },

    ...osServicesParts({ page, call: pageCall(page), hostExec, host }),

    hid: {
      on: async () => {
        if (!keyWatch) watchKeys();
        const start = Date.now();
        while (Date.now() - keyWatchAt > 2000) {
          if (Date.now() - start > 10_000) throw new Error(`${remoteHost} does not report its key presses`);
          await new Promise(resolve => setTimeout(resolve, 100));
        }
        Object.assign(keys, newKeys());
        sends.length = 0;
        keySends.length = 0;
        moveSends.length = 0;
        reports.length = 0;
        tickAt = 0;
        answers = keyAnswers();
        await startMouse();
        keyTimer = setInterval(keyTick, KEY_PERIOD_MS);
      },
      off: async () => {
        clearInterval(keyTimer);
        keyTimer = null;
        await page.evaluate(() => window.__combinedLoadMouse?.stop()).catch(() => undefined);
        await releaseKeys();
      },
      isOn: () => keyTimer !== null,
      works: on => !on || (Date.now() - keyReceivedAt < 500 && keys.mouseReceived > 0),
      sample: () => {
        judgeKeys(Date.now());
        const sample = { ...keys, sends: sends.splice(0), keys: keySends.splice(0), moves: moveSends.splice(0), reports: reports.splice(0) };
        keys.latencyMaxMs = null;
        keys.tickLagMaxMs = null;
        return sample;
      },
    },

    slowKeys: {
      on: async () => {
        Object.assign(slow, { answers: keyAnswers(), clickedAt: 0, sent: 0, unanswered: 0, latencyMaxMs: null, answered: 0, judged: [] });
        slow.timer = setInterval(slowTick, KEY_PERIOD_MS);
        slowTick();
      },
      off: async () => {
        clearInterval(slow.timer);
        slow.timer = null;
        await releaseKeys();
      },
      isOn: () => slow.timer !== null,
      works: async on => {
        if (!on) return true;
        await slowTick();
        return slow.answered > 0;
      },
      sample: () => {
        judgeSlowKeys(Date.now());
        const sample = { sent: slow.sent, unanswered: slow.unanswered, latencyMaxMs: slow.latencyMaxMs, keys: slow.judged.splice(0) };
        slow.latencyMaxMs = null;
        return sample;
      },
    },
  };

  const postUpload = (uploadId, bytes, onRequest = () => {}, content = null) => new Promise((resolve, reject) => {
    const target = new URL(`/storage/upload?uploadId=${encodeURIComponent(uploadId)}`, deviceUrl());
    const request = (target.protocol === 'https:' ? https : http).request(target, {
      method: 'POST', headers: { 'Content-Type': 'application/octet-stream', 'Content-Length': bytes },
    });
    onRequest(request);
    request.on('error', reject);
    request.on('response', response => {
      response.resume();
      response.on('end', () => resolve(response.statusCode));
    });
    const chunk = Buffer.alloc(64 * 1024, 'combined-load ');
    let queued = 0;
    const write = () => {
      while (queued < bytes && !request.destroyed) {
        const length = Math.min(chunk.length, bytes - queued);
        const part = content ? content.subarray(queued, queued + length) : chunk.subarray(0, length);
        queued += part.length;
        if (!request.write(part)) {
          request.once('drain', write);
          return;
        }
      }
      if (queued >= bytes) request.end();
    };
    write();
  });

  const kept = out => out.trim().replace(/\s+/g, ', ');
  const stopReading = async (then = 'true') => {
    if (!host.releaseMedia) {
      await hostExec(`(${host.stopReader}); ${then}`);
      return '';
    }
    return kept(await hostExec(`(${host.stopReader}); ${then}; ${host.releaseMedia}`));
  };

  const mountSwitch = (name, type, mount, prepare) => ({
    prepare: async () => {
      if (host.canRead) await hostExec(host.canRead);
      return prepare?.();
    },
    on: async () => {
      await stopReading(host.expectBlocks(IMAGE_SUMS));
      await sound.offUsb(async () => {
        await rpc('unmountImage').catch(() => undefined);
        await mount();
      });
      mounted = name;
      await hostExec(host.startReader);
    },
    off: async () => {
      await stopReading();
      await sound.offUsb(async () => {
        await rpc('unmountImage', {}, 30_000).catch(() => undefined);
      });
      if (mounted === name) mounted = null;
    },
    isOn: async () => {
      const there = mediumOnHost({ medium: cdrom, at: cdromAt, ended: watchEnded }, type, remoteHost);
      return there === null ? null : there && (mounted === name || mounted === null);
    },
    works: on => !on || Date.now() - readAt < 3000,
    sample: () => {
      if (!hostReports() || !cdrom) return null;
      const { bytesRead, blocksChecked, blocksWrongFirst, blocksWrongLater, readErrors } = cdrom;
      return { bytesRead, blocksChecked, blocksWrongFirst, blocksWrongLater, ...(readErrors === undefined ? {} : { readErrors }) };
    },
  });

  switches.httpMountCdrom = mountSwitch('httpMountCdrom', 'rom',
    () => rpc('mountWithHTTP', { url: image.url, mode: 'CDROM' }, 60_000));
  switches.httpMountDisk = mountSwitch('httpMountDisk', 'disk',
    () => rpc('mountWithHTTP', { url: image.url, mode: 'Disk' }, 60_000));
  let secureUrl = null;
  switches.httpsMountDisk = mountSwitch('httpsMountDisk', 'disk',
    () => rpc('mountWithHTTP', { url: secureUrl, mode: 'Disk' }, 60_000),
    async () => {
      secureUrl = (await image.secure()).url;
      return {};
    });

  switches.upload = {
    prepare: async () => {
      const { bytesFree } = await rpc('getStorageSpace');
      if (!(bytesFree >= UPLOAD_BYTES)) throw new Error(`storage has ${bytesFree} bytes free; upload needs ${UPLOAD_BYTES}`);
      return {};
    },
    on: async () => {
      await removeUploads();
      const filename = `${UPLOAD_PREFIX}${Date.now()}.img`;
      const { dataChannel } = await rpc('startStorageFileUpload', { filename, size: UPLOAD_BYTES });
      const current = { request: null, error: null };
      upload = current;
      postUpload(dataChannel, UPLOAD_BYTES, request => { current.request = request; }).then(
        status => { current.error = `the upload ended with HTTP ${status}`; },
        error => { current.error = error.message; });
    },
    off: async () => {
      upload?.request?.destroy();
      upload = null;
      await removeUploads();
    },
    isOn: () => upload !== null && upload.error === null,
    works: on => (on ? (upload?.request?.socket?.bytesWritten ?? 0) > 1024 * 1024 : switches.video.works(true)),
    sample: () => (upload ? { bytesSent: upload.request?.socket?.bytesWritten ?? 0, error: upload.error } : null),
  };

  switches.qualityChange = {
    on: () => rpc('setStreamQualityFactor', { factor: QUALITY_MEDIUM }),
    off: () => rpc('setStreamQualityFactor', { factor: QUALITY_STANDING }),
    isOn: async () => (await rpc('getStreamQualityFactor')) === QUALITY_MEDIUM,
    works: () => switches.video.works(true),
  };

  switches.noisePicture = {
    on: async () => { image.served.pageNoise = true; },
    off: async () => { image.served.pageNoise = false; },
    isOn: () => {
      const shown = pageNow();
      if (!shown) return image.served.pageNoise ? null : false;
      return noisePictureOn(shown);
    },
    works: () => switches.video.works(true),
    sample: () => {
      const { width, height, screenWidth, screenHeight } = pageNow() ?? {};
      return width === undefined ? null : { width, height, screenWidth, screenHeight };
    },
  };

  let usbCycle = null;
  switches.usbEmulation = {
    on: async () => {
      const cycle = usbCycle = { back: false, mount: mounted, keys: keyTimer !== null };
      if (cycle.mount) await stopReading();
      await sound.offUsb(async () => {
        await rpc('setUsbEmulationState', { enabled: false });
        await sleep(USB_OFF_MS);
        await rpc('setUsbEmulationState', { enabled: true });
      });
      if (cycle.mount) {
        await until(async () => (await switches[cycle.mount].isOn()) === true, 30_000,
          `${remoteHost} does not have the JetKVM's medium again 30 s after USB emulation came back on`);
        await hostExec(host.startReader);
      }
      cycle.back = true;
    },
    off: async () => {
      usbCycle = null;
      if ((await rpc('getUsbEmulationState')) !== true) await rpc('setUsbEmulationState', { enabled: true });
    },
    isOn: () => usbCycle !== null && usbCycle.back,
    works: async on => {
      if (!on) return true;
      const video = await switches.video.works(true);
      if (video !== true) return video;
      if (usbCycle.mount && Date.now() - readAt >= 3000) return 'the host has not read the mounted image in the last 3 s';
      if (usbCycle.keys && Date.now() - keyReceivedAt >= 500) return 'the host has seen no key in the last half second';
      return true;
    },
  };

  let cdp = null;
  switches.packetLoss = packetLossSwitch({
    emulate: async conditions => {
      cdp ??= await page.context().newCDPSession(page);
      await cdp.send('Network.enable');
      await cdp.send('Network.emulateNetworkConditions', conditions);
    },
    video: videoCounts,
  });

  const useHereButton = () => page.getByRole('button', { name: 'Use Here' });
  const watchSockets = async tab => {
    const signaling = signalingSockets();
    const session = await page.context().newCDPSession(tab);
    for (const name of SOCKET_EVENTS) session.on(name, params => signaling.event(name, params, Date.now()));
    await session.send('Network.enable');
    return { sockets: signaling.sockets, end: () => session.detach().catch(() => undefined) };
  };
  let firstTabSockets = null;
  switches.takeover = takeoverSwitch({
    openTab: async () => {
      const tab = await page.context().newPage();
      const signaling = await watchSockets(tab);
      return {
        load: () => tab.goto(deviceUrl(), { waitUntil: 'commit', timeout: 30_000 }),
        sockets: signaling.sockets,
        peers: () => tab.evaluate(peerConnections).catch(() => null),
        firstFrame: timeoutMs => tab.evaluate(firstFrame, timeoutMs),
        close: () => tab.close(),
      };
    },
    first: {
      watch: async () => {
        await firstTabSockets?.end();
        firstTabSockets = await watchSockets(page);
      },
      endWatch: async () => {
        await firstTabSockets?.end();
        firstTabSockets = null;
      },
      sockets: () => firstTabSockets?.sockets() ?? [],
      peers: () => page.evaluate(peerConnections).catch(() => null),
      useHereShown: timeoutMs => useHereButton().waitFor({ state: 'visible', timeout: timeoutMs }).then(() => Date.now(), () => null),
      useHere: async () => {
        await page.evaluate(() => {
          window.__combinedLoadClick = new Promise(resolve => {
            document.addEventListener('click', () => resolve(Date.now()), { capture: true, once: true });
          });
        });
        await useHereButton().click({ timeout: 5000 });
        return page.evaluate(() => window.__combinedLoadClick);
      },
      firstFrame: timeoutMs => page.evaluate(firstFrame, timeoutMs),
      has: async () => ({ video: await switches.video.isOn(), useHere: await useHereButton().isVisible().catch(() => false) }),
    },
    sessionBack: async () => (await switches.video.isOn()) && (await switches.video.works(true)) === true,
  });

  const pageClock = beepClock();
  image.served.onPageReport = pageClock.report;
  const hearNow = take => page.evaluate(hearScript(take)).catch(() => null);
  let beepsHeard = 0;
  let heardHistory = [];
  switches.audio = {
    prepare: async () => {
      if ((await rpc('getUsbDevices')).audio === false) {
        throw new Error('the list has audio; the JetKVM USB devices have no audio device');
      }
      if (host.fullVolume) await hostExec(host.fullVolume);
      return {};
    },
    on: async () => {
      await rpc('setAudioConfig', { params: { enabled: true } });
      beepsHeard = 0;
      heardHistory = [];
      sound.turn(true);
    },
    off: async () => {
      sound.turn(false);
      await rpc('setAudioConfig', { params: { enabled: false } }).catch(() => undefined);
    },
    isOn: async () => (await rpc('getAudioConfig')).enabled === true,
    works: async on => {
      const shown = pageNow();
      if (!on) return shown?.sound === false || 'the target page has not reported its sound off';
      if (!shown?.audioOutput) return `the browser of the target page on ${remoteHost} has no audio output of the JetKVM`;
      if (!shown.sound) return 'the target page does not play its sound on the JetKVM audio output';
      const heard = await hearNow(false);
      const now = Date.now();
      heardHistory = heardHistory.filter(entry => now - entry.t < 1300);
      const before = heardHistory.find(entry => now - entry.t >= 1000);
      heardHistory.push({ t: now, heard });
      const level = levelBetween(heard, before?.heard);
      if (level === undefined) return 'the browser has no report of the JetKVM sound for the last second';
      return level >= AUDIO_HEARD_LEVEL || `sound level ${level.toFixed(4)} < ${AUDIO_HEARD_LEVEL}`;
    },
    sample: async () => {
      const heard = await hearNow(true);
      if (!heard) return null;
      const { beeps, ...received } = heard;
      beepsHeard += beeps.length;
      return {
        ...received, pageSound: pageNow()?.sound ?? null, beeps: beepsHeard,
        beepsAt: beeps.map(at => Math.round(at * 10) / 10), beepClock: pageClock.now(),
      };
    },
  };

  const hostMediaButton = async (clickId, shownId) => {
    const popover = page.getByTestId('host-media-popover');
    const toggle = page.getByTestId('action-bar-host-media');
    if (!(await popover.isVisible())) await toggle.click();
    await page.getByTestId(clickId).click();
    await page.getByTestId(shownId).waitFor();
    await toggle.click();
    await popover.waitFor({ state: 'hidden' });
  };
  const hostMedia = ({ part, wish, shared, state, works, sent = null }) => ({
    prepare: async () => {
      if ((await rpc('getUsbDevices'))[part] !== true) {
        throw new Error(`the list has ${part}; the JetKVM USB devices have no ${part}`);
      }
      return {};
    },
    on: async () => {
      image.served[wish] = true;
      if (!(await page.evaluate(shared))) await hostMediaButton(`host-media-${part}-share`, `host-media-${part}-stop`);
    },
    off: async () => {
      if (await page.evaluate(shared)) await hostMediaButton(`host-media-${part}-stop`, `host-media-${part}-share`);
      image.served[wish] = false;
    },
    isOn: () => page.evaluate(shared).catch(() => false),
    works: async on => {
      const shown = pageNow();
      if (!shown) return `the target page on ${remoteHost} has not reported for 3 s`;
      if (!on) return shown[part] === null || `the target page on ${remoteHost} still has ${part} open`;
      if (!shown[`${part}Input`]) return `the target page on ${remoteHost} has no ${part} of the JetKVM`;
      if (!shown[part]) return `the target page has not opened ${part}` + (shown.mediaError ? ` (${shown.mediaError})` : '');
      return works(shown[part]);
    },
    sample: async () => {
      const shown = pageNow();
      return {
        ...await rpc(state).catch(() => null), hostReports: Boolean(shown), host: shown?.[part] ?? null,
        ...(sent ? { sent: await page.evaluate(sent).catch(() => null) } : {}),
      };
    },
  });
  switches.camera = hostMedia({
    part: 'camera', wish: 'pageCamera', state: 'getCameraState',
    shared: () => Boolean(window.__kvmTestHooks?.getCameraSendStats?.()),
    sent: () => window.__kvmTestHooks?.getCameraSendStats?.() ?? null,
    works: ({ framesPerSecond }) => framesPerSecond >= CAMERA_WORKS_FPS || `camera FPS ${framesPerSecond} < ${CAMERA_WORKS_FPS}`,
  });
  switches.microphone = hostMedia({
    part: 'microphone', wish: 'pageMicrophone', state: 'getMicrophoneState',
    shared: () => Boolean(window.__kvmTestHooks?._getPeerConnection?.()?.getSenders().some(sender => sender.track?.kind === 'audio')),
    works: ({ level }) => level >= MICROPHONE_WORKS_LEVEL || `microphone level ${level.toFixed(4)} < ${MICROPHONE_WORKS_LEVEL}`,
  });

  switches.mqtt = mqttSwitch({ rpc, address: new URL(image.base).hostname });

  const ts = tailscaleSwitch({
    page,
    url: deviceUrl,
    rpc,
    keyFile: tailscale.keyFile ?? null,
    controlUrl: tailscale.controlUrl ?? '',
    headscaleContainer: tailscale.headscaleContainer ?? null,
    headscaleUser: tailscale.headscaleUser ?? 'e2e',
    peerContainer: tailscale.peerContainer ?? null,
    switchPage: tailscale.switchPage ?? !tailscale.peerContainer,
  });
  switches.tailscale = ts;

  const DEFAULT_EXIT_NODE_URL = 'https://fsn1-speed.hetzner.com/100MB.bin';
  switches.tailscaleExitNode = tailscaleExitNodeSwitch({
    rpc,
    getAddress: () => ts.address(),
    streamUrl: () => exitNodeUrl || DEFAULT_EXIT_NODE_URL,
    headscaleContainer: tailscale.headscaleContainer ?? null,
    peerContainer: tailscale.peerContainer ?? null,
    streams: exitNodeStreams,
  });

  const vnc = vncServer({ rpc });
  const vncAddress = () => new URL(url).hostname;
  switches.vnc = vncSwitch({ server: vnc, address: vncAddress, encodings: JPEG_ENCODINGS, expects: ['jpeg'] });
  switches.vncH264 = vncSwitch({ server: vnc, address: vncAddress, encodings: H264_ENCODINGS, expects: ['h264'] });

  switches.https = httpsSwitch({
    withRpc: httpsCalls({
      page, rpc,
      hasSession: () => switches.video.isOn(),
      ownRpc: async use => {
        const ctx = await page.context().browser().newContext({ ignoreHTTPSErrors: true });
        try {
          const own = await ctx.newPage();
          await own.goto(url, { waitUntil: 'domcontentloaded' });
          return await use(pageRpc(own));
        } finally {
          await ctx.close();
        }
      },
    }),
    portOpen: () => new Promise(resolve => {
      const socket = net.connect({ host: new URL(httpsUrl).hostname, port: 443 });
      socket.setTimeout(2000, () => { socket.destroy(); resolve(false); });
      socket.once('connect', () => { socket.destroy(); resolve(true); });
      socket.once('error', () => resolve(false));
    }),
    trust: () => trustCertificateOf(httpsUrl),
    setSecure: on => { secure = on; },
    reload: async () => {
      if (page.url().startsWith('http')) await page.goto(deviceUrl(), { waitUntil: 'domcontentloaded' });
    },
    works: async () => {
      if (!page.url().startsWith('http')) return true;
      if (!(await switches.video.isOn())) return 'the page has no video after moving to the other port';
      return switches.video.works(true);
    },
  });

  const ordered = Object.fromEntries(VARIABLES.map(name => [name, switches[name]]));
  const close = async () => {
    watch.kill();
    keyWatch?.kill();
    await hostExec(host.closePage).catch(error => console.error(`cleanup: ${error.message}`));
    image.close();
  };
  const storedSettings = async () => setDefaults(rpc);
  return { switches: ordered, host: host.system, hostExec, hostReports, showPage, storedSettings, close };
}
