import crypto from 'node:crypto';
import net from 'node:net';

export const ENCODING_RAW = 0;
export const ENCODING_TIGHT = 7;
export const ENCODING_H264 = 50;
export const ENCODING_DESKTOP_SIZE = -223;
export const ENCODING_JPEG_QUALITY_8 = -24;

const SECURITY_VNC_AUTH = 2;
const TIGHT_JPEG = 0x90;
const CONNECT_TIMEOUT_MS = 10_000;

export const JPEG_ENCODINGS = [ENCODING_TIGHT, ENCODING_JPEG_QUALITY_8, ENCODING_DESKTOP_SIZE];
export const H264_ENCODINGS = [ENCODING_H264, ENCODING_TIGHT, ENCODING_JPEG_QUALITY_8, ENCODING_DESKTOP_SIZE];

export function vncAuthResponse(password, challenge) {
  const key = Buffer.alloc(8);
  Buffer.from(password, 'latin1').copy(key, 0, 0, 8);
  for (let i = 0; i < key.length; i++) {
    let reversed = 0;
    for (let bit = 0; bit < 8; bit++) reversed |= ((key[i] >> bit) & 1) << (7 - bit);
    key[i] = reversed;
  }
  const cipher = crypto.createCipheriv('des-ede3-ecb', Buffer.concat([key, key, key]), null);
  cipher.setAutoPadding(false);
  return Buffer.concat([cipher.update(challenge), cipher.final()]);
}

function byteReader(socket) {
  const chunks = [];
  let buffered = 0;
  let wanted = null;
  let failure = null;
  const serve = () => {
    if (!wanted) return;
    if (failure) {
      const { reject } = wanted;
      wanted = null;
      reject(failure);
      return;
    }
    if (buffered < wanted.count) return;
    const all = chunks.length === 1 ? chunks[0] : Buffer.concat(chunks);
    const { count, resolve } = wanted;
    wanted = null;
    chunks.length = 0;
    buffered = all.length - count;
    if (buffered > 0) chunks.push(all.subarray(count));
    resolve(all.subarray(0, count));
  };
  socket.on('data', chunk => {
    chunks.push(chunk);
    buffered += chunk.length;
    serve();
  });
  const end = error => {
    failure ??= error ?? new Error('the JetKVM closed the VNC connection');
    serve();
  };
  socket.on('error', end);
  socket.on('close', () => end());
  return count => new Promise((resolve, reject) => {
    wanted = { count, resolve, reject };
    serve();
  });
}

export async function connectViewer({ host, port, password, encodings }) {
  const socket = net.connect({ host, port });
  socket.setNoDelay(true);
  const read = byteReader(socket);
  const stats = { connected: false, frames: 0, bytes: 0, encoding: null, width: 0, height: 0, error: null };
  const timer = setTimeout(() => socket.destroy(new Error(`no VNC session with ${host}:${port} in ${CONNECT_TIMEOUT_MS} ms`)), CONNECT_TIMEOUT_MS);

  const request = incremental => {
    const message = Buffer.alloc(10);
    message[0] = 3;
    message[1] = incremental ? 1 : 0;
    message.writeUInt16BE(stats.width, 6);
    message.writeUInt16BE(stats.height, 8);
    socket.write(message);
  };

  const handshake = async () => {
    const version = (await read(12)).toString('latin1');
    if (!version.startsWith('RFB 003.')) throw new Error(`unexpected VNC greeting ${JSON.stringify(version)}`);
    socket.write('RFB 003.008\n');
    const count = (await read(1))[0];
    if (count === 0) {
      const length = (await read(4)).readUInt32BE();
      throw new Error(`the JetKVM refused the VNC connection: ${(await read(length)).toString()}`);
    }
    const types = await read(count);
    if (!types.includes(SECURITY_VNC_AUTH)) throw new Error(`the JetKVM offers no VNC password sign-in: ${[...types]}`);
    socket.write(Buffer.from([SECURITY_VNC_AUTH]));
    socket.write(vncAuthResponse(password, await read(16)));
    if ((await read(4)).readUInt32BE() !== 0) {
      const length = (await read(4)).readUInt32BE();
      throw new Error(`VNC sign-in failed: ${(await read(length)).toString()}`);
    }
    socket.write(Buffer.from([1]));
    const init = await read(24);
    stats.width = init.readUInt16BE(0);
    stats.height = init.readUInt16BE(2);
    await read(init.readUInt32BE(20));

    const message = Buffer.alloc(4 + 4 * encodings.length);
    message[0] = 2;
    message.writeUInt16BE(encodings.length, 2);
    encodings.forEach((encoding, index) => message.writeInt32BE(encoding, 4 + 4 * index));
    socket.write(message);
    request(false);
    stats.connected = true;
    clearTimeout(timer);
  };

  const update = async () => {
    const header = await read(4);
    if (header[0] !== 0) throw new Error(`unexpected VNC message ${header[0]}`);
    let pictures = 0;
    let resized = false;
    for (let left = header.readUInt16BE(2); left > 0; left--) {
      const rect = await read(12);
      const width = rect.readUInt16BE(4);
      const height = rect.readUInt16BE(6);
      const encoding = rect.readInt32BE(8);
      if (encoding === ENCODING_DESKTOP_SIZE) {
        stats.width = width;
        stats.height = height;
        resized = true;
      } else if (encoding === ENCODING_TIGHT) {
        const control = (await read(1))[0];
        if (control !== TIGHT_JPEG) throw new Error(`Tight rectangle is not a JPEG: control ${control}`);
        let length = 0;
        for (let shift = 0; shift <= 14; shift += 7) {
          const part = (await read(1))[0];
          length |= (shift === 14 ? part : part & 0x7f) << shift;
          if (shift < 14 && !(part & 0x80)) break;
        }
        const data = await read(length);
        if (data[0] !== 0xff || data[1] !== 0xd8) throw new Error('Tight rectangle does not start with a JPEG marker');
        stats.bytes += length;
        stats.encoding = 'jpeg';
        pictures = 1;
      } else if (encoding === ENCODING_H264) {
        const lengths = await read(8);
        const length = lengths.readUInt32BE(0);
        await read(length);
        stats.bytes += length;
        stats.encoding = 'h264';
        pictures++;
      } else if (encoding === ENCODING_RAW) {
        await read(width * height * 4);
        stats.bytes += width * height * 4;
        stats.encoding = 'raw';
        pictures = 1;
      } else {
        throw new Error(`unexpected VNC encoding ${encoding}`);
      }
    }
    stats.frames += pictures;
    request(!resized);
  };

  const done = (async () => {
    try {
      await handshake();
      for (;;) await update();
    } catch (error) {
      stats.error ??= error.message;
    } finally {
      clearTimeout(timer);
      stats.connected = false;
      socket.destroy();
    }
  })();

  const end = Date.now() + CONNECT_TIMEOUT_MS;
  while (!stats.connected && stats.error === null && Date.now() < end) {
    await new Promise(resolve => setTimeout(resolve, 20));
  }
  if (!stats.connected) {
    socket.destroy();
    await done;
    throw new Error(stats.error ?? `no VNC session with ${host}:${port}`);
  }
  return {
    stats: () => ({ ...stats, at: Date.now() }),
    close: async () => {
      stats.error ??= 'closed';
      socket.destroy();
      await done;
    },
  };
}

export function vncServer({ rpc }) {
  const password = crypto.randomBytes(6).toString('base64url');
  let users = 0;
  let before = null;
  const restore = async () => {
    if (!before) return;
    const errors = [];
    await rpc('setVNCPassword', { password: '' }, 30_000).catch(error => errors.push(error));
    await rpc('setVNCEnabled', { enabled: before.enabled }, 30_000).catch(error => errors.push(error));
    if (errors.length > 0) throw errors[0];
    before = null;
  };
  return {
    password,
    acquire: async () => {
      if (!before) {
        const state = await rpc('getVNCState');
        if (state.vncPassword) throw new Error('the JetKVM already has a VNC password; remove it before this run');
        before = state;
        try {
          await rpc('setVNCPassword', { password });
          await rpc('setVNCEnabled', { enabled: true });
        } catch (error) {
          await restore().catch(() => undefined);
          throw error;
        }
      }
      users++;
      return before.port;
    },
    release: async () => {
      if (users > 0) users--;
      if (users === 0) await restore();
    },
    settle: async () => {
      if (users === 0) await restore();
    },
  };
}

export function vncSwitch({ server, address, encodings, expects, connect = connectViewer }) {
  let viewer = null;
  let holdsServer = false;
  const release = async () => {
    if (!holdsServer) return server.settle();
    await server.release();
    holdsServer = false;
  };
  return {
    on: async () => {
      const port = await server.acquire();
      holdsServer = true;
      try {
        viewer = await connect({ host: address(), port, password: server.password, encodings });
      } catch (error) {
        await release();
        throw error;
      }
    },
    off: async () => {
      if (viewer) await viewer.close();
      viewer = null;
      await release();
    },
    isOn: () => Boolean(viewer?.stats().connected),
    works: on => {
      if (!on) return true;
      const { frames, encoding, error } = viewer.stats();
      if (error) return `the VNC viewer stopped: ${error}`;
      if (frames === 0) return 'the VNC viewer got no picture';
      if (expects && !expects.includes(encoding)) return `the VNC viewer got ${encoding}, not ${expects.join(' or ')}`;
      return true;
    },
    sample: () => viewer?.stats() ?? null,
  };
}
