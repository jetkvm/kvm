import { createRequire } from 'node:module';
import path from 'node:path';
import tls from 'node:tls';
import { inflateRawSync } from 'node:zlib';

export function launchBrowser(root, { anyCertificate = false, media = null } = {}) {
  const require = createRequire(path.join(root, 'ui', 'node_modules') + path.sep);
  const { chromium } = require('playwright-core');
  return chromium.launch({
    headless: true,
    handleSIGINT: false,
    handleSIGTERM: false,
    ...(process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE
      ? { executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE } : { channel: 'chrome' }),
    args: ['--autoplay-policy=no-user-gesture-required', '--disable-audio-output', '--disable-accelerated-video-decode',
      ...(anyCertificate ? ['--ignore-certificate-errors'] : []),
      ...(media ? ['--use-fake-ui-for-media-stream', '--use-fake-device-for-media-stream=fps=30',
        `--use-file-for-fake-audio-capture=${media.audioFile}`, `--unsafely-treat-insecure-origin-as-secure=${media.origin}`] : [])],
  });
}

export async function hardwareVideoDecoders(browser) {
  const session = await browser.newBrowserCDPSession();
  try {
    return (await session.send('SystemInfo.getInfo')).gpu?.videoDecoding ?? [];
  } finally {
    await session.detach().catch(() => undefined);
  }
}

export function pageCall(page) {
  return (method, params, timeoutMs) =>
    page.evaluate(([m, p, timeout]) => new Promise((resolve, reject) => {
      const hooks = window.__kvmTestHooks;
      if (!hooks) return reject(new Error(`${m}: the page has no RPC channel`));
      hooks.sendJsonRpc(m, p, r => (r.error
        ? reject(new Error(`${m}: ${r.error.message}${r.error.data ? `: ${r.error.data}` : ''}`))
        : resolve(r.result)), timeout);
    }), [method, params, timeoutMs]);
}

export function pageRpc(page) {
  const call = pageCall(page);
  return async (method, params = {}, timeoutMs = 10_000) => {
    const end = Date.now() + 15_000;
    for (;;) {
      try {
        return await call(method, params, timeoutMs);
      } catch (e) {
        if (!/RPC data channel not available|has no RPC channel/.test(e.message) || Date.now() > end) throw e;
        await new Promise(resolve => setTimeout(resolve, 500));
      }
    }
  };
}

export function readDiagnostics(zip) {
  const start = 30 + zip.readUInt16LE(26) + zip.readUInt16LE(28);
  const data = zip.subarray(start, start + zip.readUInt32LE(18));
  return JSON.parse((zip.readUInt16LE(8) === 8 ? inflateRawSync(data) : data).toString('utf8'));
}

export async function diagnostics(url) {
  const response = await fetch(new URL('/diagnostics', url), { signal: AbortSignal.timeout(10_000) });
  return readDiagnostics(Buffer.from(await response.arrayBuffer()));
}

export async function trustCertificateOf(url) {
  const { protocol, hostname, port } = new URL(url);
  if (protocol !== 'https:') return false;
  if (typeof tls.setDefaultCACertificates !== 'function') {
    throw new Error('an https address of the JetKVM needs Node.js 22.19 or a later 22.x release, or 24.5 or later (tls.setDefaultCACertificates)');
  }
  const certificate = await new Promise((resolve, reject) => {
    const socket = tls.connect({ host: hostname, port: Number(port) || 443, rejectUnauthorized: false, timeout: 10_000 }, () => {
      resolve(socket.getPeerX509Certificate());
      socket.destroy();
    });
    socket.on('timeout', () => socket.destroy(new Error(`${hostname} did not complete a TLS handshake in 10 s`)));
    socket.on('error', reject);
  });
  const host = hostname.replace(/^\[|\]$/g, '').toLowerCase();
  const names = (certificate.subjectAltName ?? '').split(', ').filter(Boolean);
  const theDevice = entry => {
    if (!entry.startsWith('DNS:')) return true;
    const name = entry.slice(4).toLowerCase();
    return name === host || !name.includes('.') || name.endsWith('.local');
  };
  const other = names.filter(entry => !theDevice(entry));
  if (names.length === 0 || other.length > 0) {
    throw new Error(`the certificate of ${hostname} names ${other.length ? other.join(', ') : 'no host'}: ` +
      'the tool trusts only a certificate that names the JetKVM');
  }
  tls.setDefaultCACertificates([...tls.getCACertificates('default'), certificate.toString()]);
  return true;
}
