import { sleep } from './driver.mjs';

export const SOCKET_MS = 10_000;
export const SESSION_MS = 20_000;
export const USE_HERE_SHOWN_MS = 5000;

export const firstFrame = timeoutMs => new Promise(resolve => {
  const end = performance.now() + timeoutMs;
  const look = async () => {
    const pc = window.__kvmTestHooks?._getPeerConnection?.();
    let frames = 0;
    if (pc && pc.connectionState !== 'closed') {
      const reports = await pc.getStats().catch(() => null);
      reports?.forEach(report => {
        if (report.type === 'inbound-rtp' && report.kind === 'video') frames = report.framesDecoded ?? 0;
      });
    }
    if (frames > 0) resolve(Date.now());
    else if (performance.now() >= end) resolve(null);
    else setTimeout(look, 10);
  };
  look();
});

export const peerConnections = () => {
  const peers = window.__combinedLoadTakeoverPeers ??= { seen: new WeakSet(), count: 0 };
  const pc = window.__kvmTestHooks?._getPeerConnection?.();
  if (pc && !peers.seen.has(pc)) {
    peers.seen.add(pc);
    peers.count++;
  }
  return peers.count;
};

export function signalingSockets() {
  const sockets = new Map();
  const isSignaling = address => {
    try {
      return new URL(address).pathname.startsWith('/webrtc/signaling');
    } catch {
      return false;
    }
  };
  return {
    event: (name, params, at) => {
      if (name === 'Network.webSocketCreated') {
        if (isSignaling(params.url)) {
          sockets.set(params.requestId, { createdAt: at, requestAt: null, openAt: null, answer: null, closedAt: null, error: null });
        }
        return;
      }
      const socket = sockets.get(params.requestId);
      if (!socket) return;
      if (name === 'Network.webSocketWillSendHandshakeRequest') socket.requestAt ??= at;
      else if (name === 'Network.webSocketHandshakeResponseReceived') {
        if (params.response?.status === 101) socket.openAt ??= at;
        else socket.answer = params.response?.status ?? null;
      } else if (name === 'Network.webSocketClosed') socket.closedAt ??= at;
      else if (name === 'Network.webSocketFrameError') socket.error = params.errorMessage ?? 'an error';
    },
    sockets: () => [...sockets.values()].map(socket => ({ ...socket })),
  };
}
export const SOCKET_EVENTS = ['Network.webSocketCreated', 'Network.webSocketWillSendHandshakeRequest',
  'Network.webSocketHandshakeResponseReceived', 'Network.webSocketClosed', 'Network.webSocketFrameError'];

function describeSockets(sockets, from) {
  if (sockets.length === 0) return 'the page made no signaling socket';
  const after = at => `${at - from} ms`;
  return sockets.map((socket, index) => (sockets.length > 1 ? `socket ${index + 1}: ` : '') + [
    `the page made the socket after ${after(socket.createdAt)}`,
    socket.requestAt === null ? 'the browser sent no request for it' : `the browser sent its request after ${after(socket.requestAt)}`,
    socket.answer !== null ? `the Mini answered with HTTP ${socket.answer}` : 'no answer came',
    ...(socket.error ? [`the browser reports "${socket.error}"`] : []),
    ...(socket.closedAt === null ? [] : [`the socket closed after ${after(socket.closedAt)}`]),
  ].join(', ')).join('; ');
}

export function takeoverSwitch({ openTab, first, sessionBack, now = Date.now, wait = sleep }) {
  let times = null;
  let tab = null;
  let returned = false;
  let settled = null;
  const connections = async () => {
    const mine = await first.peers();
    const other = tab ? await tab.peers() : 0;
    if (mine === null || other === null) return null;
    return { sockets: (await first.sockets()).length + (tab?.sockets().length ?? 0), peers: mine + other };
  };
  const closeTab = async () => {
    const open = tab;
    tab = null;
    await open?.close().catch(() => undefined);
  };
  return {
    on: async () => {
      await closeTab();
      returned = false;
      settled = null;
      times = { loadAt: null, socketMadeAt: null, socketRequestAt: null, socketAt: null, frameAt: null, useHereShownAt: null, useHereAt: null,
        backSocketMadeAt: null, backSocketRequestAt: null, backSocketAt: null, backAt: null, socketsMade: 0, backSocketsMade: 0 };
      await first.watch();
      tab = await openTab();
      const loadAt = times.loadAt = now();
      try {
        await tab.load();
      } catch (e) {
        throw new Error(`the second tab did not load the Mini's page: ${e.message.split('\n')[0]}`);
      }
      const opened = () => tab.sockets().find(socket => socket.openAt !== null);
      while (!opened() && now() - loadAt < SOCKET_MS) await wait(20);
      const socket = opened();
      times.socketsMade = tab.sockets().length;
      if (!socket) {
        const has = await first.has();
        throw new Error(`the second tab's signaling socket did not open in ${SOCKET_MS / 1000} s: ${describeSockets(tab.sockets(), loadAt)}; ` +
          `the first tab ${has.useHere ? 'shows "Use Here"' : has.video ? 'still has its session' : 'has no session and does not show "Use Here"'}`);
      }
      times.socketMadeAt = socket.createdAt;
      times.socketRequestAt = socket.requestAt;
      times.socketAt = socket.openAt;
      times.frameAt = await tab.firstFrame(Math.max(1, SESSION_MS - (now() - loadAt)));
      if (times.frameAt === null) {
        throw new Error(`the second tab has no video ${SESSION_MS / 1000} s after its load began; its signaling socket opened after ${socket.openAt - loadAt} ms`);
      }
      times.useHereShownAt = await first.useHereShown(USE_HERE_SHOWN_MS);
      if (times.useHereShownAt === null) {
        throw new Error(`the first tab does not show "Use Here" ${USE_HERE_SHOWN_MS / 1000} s after the second tab had video`);
      }
      const useHereAt = times.useHereAt = await first.useHere();
      times.backAt = await first.firstFrame(SESSION_MS);
      const since = (await first.sockets()).filter(made => made.createdAt >= useHereAt);
      const back = since.find(made => made.openAt !== null);
      times.backSocketMadeAt = back?.createdAt ?? null;
      times.backSocketRequestAt = back?.requestAt ?? null;
      times.backSocketAt = back?.openAt ?? null;
      times.backSocketsMade = since.length;
      if (times.backAt === null) {
        throw new Error(`the first tab has no video ${SESSION_MS / 1000} s after "Use Here": ` +
          (back ? `its signaling socket opened after ${back.openAt - useHereAt} ms` : describeSockets(since, useHereAt)));
      }
      returned = true;
      settled = await connections();
    },
    off: async () => {
      times = null;
      returned = false;
      settled = null;
      await closeTab();
      await first.endWatch();
    },
    isOn: () => times !== null && times.backAt !== null,
    works: on => !on || sessionBack(),
    sample: async () => {
      if (!times) return null;
      if (returned) settled ??= await connections();
      const now = settled && await connections();
      if (!now) return { ...times, newConnections: null };
      return { ...times, newConnections: now.sockets - settled.sockets + now.peers - settled.peers };
    },
  };
}
