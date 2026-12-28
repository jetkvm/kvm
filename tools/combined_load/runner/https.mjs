import { sleep } from './driver.mjs';

const SELF_SIGNED = { state: { mode: 'self-signed', certificate: '', privateKey: '' } };
const DISABLED = { state: { mode: 'disabled', certificate: '', privateKey: '' } };
const notFound = error => /not found/i.test(error.message);

export function httpsCalls({ page, rpc, hasSession, ownRpc, wait = sleep, now = Date.now, sessionMs = 30_000 }) {
  const noChannel = error => /RPC data channel not available|has no RPC channel/.test(error.message);
  return async use => {
    if (page.url().startsWith('http')) {
      for (const end = now() + sessionMs; !(await hasSession()) && now() < end;) await wait(250);
      if (await hasSession()) {
        try {
          return await use(rpc);
        } catch (error) {
          if (!noChannel(error)) throw error;
        }
      }
      const back = page.url();
      await page.goto('about:blank');
      const result = await ownRpc(use);
      await page.goto(back, { waitUntil: 'domcontentloaded' });
      return result;
    }
    return ownRpc(use);
  };
}

export function httpsSwitch({ withRpc, portOpen, trust, setSecure, reload, works = async () => true, wait = sleep, now = Date.now }) {
  let available = null;
  let on = false;
  const port = async (open, seconds = 30) => {
    for (const end = now() + seconds * 1000; (await portOpen()) !== open;) {
      if (now() >= end) throw new Error(`the Mini's HTTPS port is ${open ? 'not open' : 'still open'} ${seconds} s after its TLS mode was set`);
      await wait(250);
    }
  };
  return {
    available: async () => (available ??= await withRpc(async rpc =>
      (await rpc('getDeviceCapabilities').catch(error => { if (notFound(error)) return []; throw error; })).includes('tls'))),
    on: async () => {
      await withRpc(async rpc => {
        if ((await rpc('getTLSState')).mode === 'disabled') await rpc('setTLSState', SELF_SIGNED, 30_000);
      });
      await port(true);
      await trust();
      on = true;
      setSecure(true);
      await reload();
    },
    off: async () => {
      if (on) {
        setSecure(false);
        await reload();
      }
      await withRpc(async rpc => {
        const state = await rpc('getTLSState').catch(error => { if (notFound(error)) return null; throw error; });
        if (state === null || state.mode === 'disabled') return;
        if (state.mode === 'custom') {
          throw new Error('the Mini has a custom certificate for HTTPS, which a run would remove and could not put back; ' +
            'set its HTTPS mode to Disabled or Self-signed in the access settings before a run');
        }
        await rpc('setTLSState', DISABLED, 30_000);
      });
      await port(false);
      on = false;
    },
    isOn: async () => on && await portOpen(),
    works,
  };
}
