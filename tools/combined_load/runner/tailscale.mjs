import { execFile, spawn } from 'node:child_process';
import dns from 'node:dns/promises';
import fs from 'node:fs';
import net from 'node:net';
import { promisify } from 'node:util';

const run = promisify(execFile);

export async function tailnetPath(address, { peerContainer = null } = {}) {
  try {
    const cmd = peerContainer ? 'docker' : 'tailscale';
    const args = peerContainer ? ['exec', peerContainer, 'tailscale', 'status', '--json'] : ['status', '--json'];
    const { stdout } = await run(cmd, args, { timeout: 5000 });
    const peer = Object.values(JSON.parse(stdout).Peer ?? {}).find(node => node.TailscaleIPs?.includes(address));
    if (!peer) return null;
    return peer.CurAddr ? 'direct' : 'derp';
  } catch {
    return null;
  }
}

async function mintHeadscaleAuthKey(container, user = 'e2e') {
  const { stdout: usersOut } = await run('docker', ['exec', container, 'headscale', 'users', 'list', '-o', 'json'], { timeout: 10_000 });
  const users = JSON.parse(usersOut);
  const found = users.find(u => u.name === user || String(u.id) === String(user));
  if (!found) throw new Error(`headscale container ${container} has no user "${user}"`);
  const { stdout } = await run('docker', ['exec', container, 'headscale', 'preauthkeys', 'create', '--user', String(found.id), '--reusable', '-e', '6h', '-o', 'json'], { timeout: 10_000 });
  const created = JSON.parse(stdout);
  if (!created?.key) throw new Error(`headscale preauthkeys create returned no key: ${stdout}`);
  return created.key;
}

async function approveHeadscaleExitRoutes(container, address) {
  const { stdout } = await run('docker', ['exec', container, 'headscale', 'nodes', 'list-routes', '-o', 'json'], { timeout: 10_000 });
  const nodes = JSON.parse(stdout);
  const node = nodes.find(n => (n.ip_addresses ?? []).includes(address));
  if (!node) throw new Error(`headscale container ${container} has no node with IP ${address}`);
  await run('docker', ['exec', container, 'headscale', 'nodes', 'approve-routes', '-i', String(node.id), '-r', '0.0.0.0/0,::/0'], { timeout: 10_000 });
}

export function tailscaleSwitch({
  page,
  url,
  rpc,
  keyFile = null,
  controlUrl = '',
  headscaleContainer = null,
  headscaleUser = 'e2e',
  peerContainer = null,
  switchPage = !peerContainer,
  path = address => tailnetPath(address, { peerContainer }),
}) {
  let address = null;
  let pathNow = null;
  let pathAt = 0;
  let previousControlUrl = null;
  const lan = () => (typeof url === 'function' ? url() : url);
  const onTailnet = () => {
    if (!switchPage) return address !== null;
    try {
      return address !== null && new URL(page.url()).hostname === address;
    } catch {
      return false;
    }
  };
  return {
    address: () => address,
    prepare: async () => {
      if (keyFile && !fs.existsSync(keyFile)) {
        throw new Error(`JETKVM_TAILSCALE_AUTH_KEY_FILE names ${keyFile}, which does not exist`);
      }
      if (!keyFile && !headscaleContainer) {
        throw new Error('tailscale needs JETKVM_TAILSCALE_AUTH_KEY_FILE or JETKVM_TAILSCALE_HEADSCALE_CONTAINER');
      }
      return {};
    },
    on: async () => {
      const before = await rpc('getTailscaleStatus');
      previousControlUrl = before.controlURL ?? '';
      const authKey = keyFile
        ? fs.readFileSync(keyFile, 'utf8').trim()
        : await mintHeadscaleAuthKey(headscaleContainer, headscaleUser);

      // Logout any prior identity if switching control planes or already logged in elsewhere.
      if (before.hasStoredState && (controlUrl !== previousControlUrl || !before.running)) {
        await rpc('logoutTailscale', {}, 30_000).catch(() => undefined);
      }
      if (controlUrl !== (await rpc('getTailscaleStatus')).controlURL) {
        await rpc('setTailscaleControlURL', { controlURL: controlUrl }, 30_000);
      }
      await rpc('setTailscaleEnabled', { enabled: true }, 30_000);
      const current = await rpc('getTailscaleStatus');
      if (!current.running || !current.self?.tailscaleIPs?.length) {
        await rpc('loginTailscale', { authKey }, 30_000);
      }

      const end = Date.now() + 60_000;
      let status;
      for (;;) {
        status = await rpc('getTailscaleStatus');
        if (status.running && status.self?.tailscaleIPs?.length) break;
        if (Date.now() >= end) {
          throw new Error(`the JetKVM did not join the tailnet in 60 s: ${status.backendState} ${status.health?.join(' ') ?? ''}`);
        }
        await new Promise(resolve => setTimeout(resolve, 250));
      }
      address = status.self.tailscaleIPs.find(ip => !ip.includes(':'));
      while (await path(address) === null) {
        if (Date.now() >= end) {
          throw new Error(`${peerContainer ? peerContainer : 'this machine'}'s Tailscale does not see ${address} 60 s after the JetKVM joined`);
        }
        await new Promise(resolve => setTimeout(resolve, 250));
      }
      if (switchPage) {
        await page.goto(`${lan().startsWith('https:') ? 'https' : 'http'}://${address}/`, { waitUntil: 'domcontentloaded' });
      }
    },
    off: async () => {
      if (switchPage && address !== null) {
        try {
          if (new URL(page.url()).hostname === address) {
            await page.goto(lan(), { waitUntil: 'domcontentloaded' });
          }
        } catch {
        }
      }
      address = null;
      pathNow = null;
      const status = await rpc('getTailscaleStatus', {}, 5000).catch(() => null);
      if (status?.exitNode?.enabled) {
        await rpc('setTailscaleExitNode', { enabled: false }, 30_000).catch(() => undefined);
      }
      if (!status || status.enabled || status.running) {
        await rpc('setTailscaleEnabled', { enabled: false }, 30_000).catch(error => {
          if (!/not found/i.test(error.message)) throw error;
        });
      }
    },
    isOn: async () => {
      const status = await rpc('getTailscaleStatus').catch(() => null);
      return Boolean(status?.running) && onTailnet();
    },
    sample: async () => {
      const status = await rpc('getTailscaleStatus', {}, 2000).catch(() => null);
      if (address && Date.now() - pathAt >= 5000) {
        pathAt = Date.now();
        pathNow = await path(address);
      }
      return {
        running: status ? Boolean(status.running) : null,
        address,
        path: pathNow,
        onTailnet: onTailnet(),
        exitNodeEnabled: status?.exitNode?.enabled ?? null,
        exitNodeApproved: status?.exitNode?.approved ?? null,
      };
    },
  };
}

export function isPublicInternetIP(ip) {
  const clean = ip.replace(/^::ffff:/i, '');
  if (net.isIPv4(clean)) {
    const [a, b] = clean.split('.').map(Number);
    if (a === 0 || a === 10 || a === 127) return false;
    if (a === 100 && b >= 64 && b <= 127) return false;
    if (a === 169 && b === 254) return false;
    if (a === 172 && b >= 16 && b <= 31) return false;
    if (a === 192 && b === 168) return false;
    if (a >= 224) return false;
    return true;
  }
  if (net.isIPv6(clean)) {
    const lower = clean.toLowerCase();
    if (lower === '::' || lower === '::1') return false;
    const head = Number.parseInt(lower.split(':')[0] || '0', 16);
    if ((head & 0xfe00) === 0xfc00) return false; // fc00::/7 ULA
    if ((head & 0xffc0) === 0xfe80) return false; // fe80::/10 link-local
    if ((head & 0xff00) === 0xff00) return false; // ff00::/8 multicast
    return true;
  }
  return false;
}

export async function verifyHostExitNodeRoute(address, targetUrl, { runFn = run, lookupFn = dns.lookup } = {}) {
  const parsed = new URL(targetUrl);
  const host = parsed.hostname.replace(/^\[|\]$/g, '');
  const resolved = net.isIP(host) ? [{ address: host }] : await lookupFn(host, { all: true });
  if (!resolved.length || !resolved.every(r => isPublicInternetIP(r.address))) {
    throw new Error(
      `tailscaleExitNode without JETKVM_TAILSCALE_PEER_CONTAINER requires a public internet stream URL (got ${targetUrl} -> ${resolved.map(r => r.address).join(', ') || 'unresolved'}); LAN/private destinations bypass exit-node routing`,
    );
  }

  let stdout;
  try {
    ({ stdout } = await runFn('tailscale', ['status', '--json'], { timeout: 5000 }));
  } catch (e) {
    throw new Error(`tailscaleExitNode without JETKVM_TAILSCALE_PEER_CONTAINER requires host tailscale routed through ${address}, but 'tailscale status --json' failed: ${e.message}`);
  }
  const st = JSON.parse(stdout);
  const activeIPs = st?.ExitNodeStatus?.TailscaleIPs ?? [];
  const online = Boolean(st?.ExitNodeStatus?.Online);
  if (!online || !activeIPs.includes(address)) {
    throw new Error(
      `tailscaleExitNode without JETKVM_TAILSCALE_PEER_CONTAINER refuses to measure unrouted host downloads: host tailscale is not using exit node ${address} (ExitNodeStatus=${JSON.stringify(st?.ExitNodeStatus ?? null)}). Set JETKVM_TAILSCALE_PEER_CONTAINER or run 'tailscale set --exit-node=${address}' first.`,
    );
  }
}

export function tailscaleExitNodeSwitch({
  rpc,
  getAddress,
  streamUrl,
  headscaleContainer = null,
  peerContainer = null,
  streams = 1,
  verifyHostRoute = verifyHostExitNodeRoute,
}) {
  let active = false;
  let totalBytes = 0;
  let errors = 0;
  let lastError = null;
  let procs = [];

  const clearPeerExitNode = async () => {
    if (!peerContainer) return;
    await run('docker', ['exec', peerContainer, 'tailscale', 'set', '--exit-node='], { timeout: 10_000 }).catch(() => undefined);
  };

  const stopWorkers = () => {
    active = false;
    for (const proc of procs) {
      try {
        proc.kill('SIGTERM');
      } catch {
      }
    }
    procs = [];
  };

  const startWorker = url => {
    if (!active) return;
    const cmd = peerContainer ? 'docker' : 'curl';
    const args = peerContainer
      ? ['exec', peerContainer, 'wget', '-q', '-T', '30', '-O', '-', url]
      : ['-sS', '-L', '--max-time', '30', url];
    const proc = spawn(cmd, args, { stdio: ['ignore', 'pipe', 'pipe'] });
    procs.push(proc);
    let stderr = '';
    proc.stdout.on('data', chunk => {
      totalBytes += chunk.length;
    });
    proc.stderr.on('data', chunk => {
      if (stderr.length < 512) stderr += chunk.toString('utf8');
    });
    proc.on('close', code => {
      procs = procs.filter(p => p !== proc);
      if (!active) return;
      if (code !== 0) {
        errors++;
        lastError = stderr.trim() || `exit ${code}`;
      }
      setTimeout(() => startWorker(url), code === 0 ? 50 : 500);
    });
  };

  return {
    prepare: async () => {
      if (!peerContainer && !streamUrl()) {
        throw new Error('tailscaleExitNode needs JETKVM_TAILSCALE_PEER_CONTAINER or a configured exit-node URL');
      }
      return { exitNodeUrl: streamUrl(), exitNodeStreams: streams };
    },
    on: async () => {
      const address = getAddress();
      if (!address) throw new Error('tailscaleExitNode requires tailscale to be on first');
      await rpc('setTailscaleExitNode', { enabled: true }, 30_000);
      if (headscaleContainer) {
        await approveHeadscaleExitRoutes(headscaleContainer, address);
      }
      const end = Date.now() + 30_000;
      let status;
      for (;;) {
        status = await rpc('getTailscaleStatus');
        if (status?.exitNode?.enabled && status?.exitNode?.approved) break;
        if (status?.exitNode?.error) throw new Error(`exit node error on JetKVM: ${status.exitNode.error}`);
        if (Date.now() >= end) {
          throw new Error(`JetKVM exit node not approved after 30 s: ${JSON.stringify(status?.exitNode)}`);
        }
        await new Promise(resolve => setTimeout(resolve, 250));
      }
      if (peerContainer) {
        const peerEnd = Date.now() + 25_000;
        for (;;) {
          try {
            await run('docker', ['exec', peerContainer, 'tailscale', 'set', '--accept-dns=true', `--exit-node=${address}`, '--exit-node-allow-lan-access=false'], { timeout: 15_000 });
            break;
          } catch (e) {
            if (Date.now() >= peerEnd) throw e;
            await new Promise(resolve => setTimeout(resolve, 500));
          }
        }
        await new Promise(resolve => setTimeout(resolve, 1000));
      } else {
        await verifyHostRoute(address, streamUrl());
      }
      totalBytes = 0;
      errors = 0;
      lastError = null;
      active = true;
      const targetUrl = streamUrl();
      for (let i = 0; i < streams; i++) startWorker(targetUrl);
    },
    off: async () => {
      stopWorkers();
      await clearPeerExitNode();
      const status = await rpc('getTailscaleStatus', {}, 5000).catch(() => null);
      if (!status || status.exitNode?.enabled) {
        await rpc('setTailscaleExitNode', { enabled: false }, 30_000).catch(() => undefined);
      }
    },
    isOn: async () => {
      const status = await rpc('getTailscaleStatus').catch(() => null);
      return Boolean(active && status?.exitNode?.enabled);
    },
    works: async on => {
      if (!on) return true;
      const status = await rpc('getTailscaleStatus').catch(() => null);
      if (!status?.exitNode?.approved) return `exit node is not approved (${JSON.stringify(status?.exitNode)})`;
      return totalBytes >= 64 * 1024 || `exit node has transferred only ${totalBytes} B so far${lastError ? ` (${lastError})` : ''}`;
    },
    sample: async () => {
      const status = await rpc('getTailscaleStatus', {}, 2000).catch(() => null);
      return {
        bytes: totalBytes,
        errors,
        lastError,
        enabled: status?.exitNode?.enabled ?? null,
        approved: status?.exitNode?.approved ?? null,
        error: status?.exitNode?.error ?? null,
      };
    },
  };
}
