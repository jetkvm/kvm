export const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

export async function until(check, timeoutMs, message) {
  const end = Date.now() + timeoutMs;
  while (!(await check())) {
    if (Date.now() > end) throw new Error(typeof message === 'function' ? message() : message);
    await sleep(250);
  }
}

export async function allOff(switches, names, { strict = false, noVideo = 'no video after 60 s', log = console.error, wait = until } = {}) {
  const attempt = async step => {
    try {
      await step();
      return true;
    } catch (e) {
      if (strict) throw e;
      log(`cleanup: ${e.message}`);
      return false;
    }
  };
  const round = async list => {
    await attempt(async () => {
      await switches.video.on();
      await wait(switches.video.isOn, 60_000, noVideo);
    });
    const failed = [];
    for (const name of list) {
      const off = await attempt(async () => {
        await switches[name].off();
        await wait(async () => (await switches[name].isOn()) === false, 60_000, `${name} is still on after 60 s`);
      });
      if (!off) failed.push(name);
    }
    await attempt(() => switches.video.off());
    return failed;
  };
  let left = await round(names.filter(name => name !== 'video').reverse());
  if (left.length > 0) {
    log(`cleanup: ${left.join(', ')} once more, from a new load of the page`);
    left = await round(left);
  }
  return left;
}

export const CHANGE_FINISH_SECONDS = 60;

export const SETTLE_CONFIRM_SECONDS = 2;
export const SETTLE_CAP_SECONDS = 60;

const SAMPLE_MS = 1000;
const SAMPLE_EARLY_MS = 100;

async function waitUntil(check, end) {
  for (;;) {
    const seen = await check();
    if (seen === true || Date.now() >= end) return seen;
    await sleep(250);
  }
}

export function settledAt(seconds, startedAt, switchedAt, confirm = SETTLE_CONFIRM_SECONDS) {
  const carried = new Set();
  let normal = [];
  let last = null;
  const waitedFor = {};
  for (const second of seconds) {
    for (const measure of second.normal) carried.delete(measure);
    if (second.t <= startedAt - SAMPLE_MS) {
      for (const { measure } of second.notNormal) carried.add(measure);
      continue;
    }
    if (second.t < switchedAt) continue;
    const own = second.notNormal.filter(({ measure }) => !carried.has(measure));
    if (own.length) {
      normal = [];
      last = own.map(({ measure, value }) => `${measure} is ${Number(value.toFixed(1))}`).join(', ');
      for (const { measure, value } of own) waitedFor[measure] = { seconds: (waitedFor[measure]?.seconds ?? 0) + 1, last: value };
      continue;
    }
    normal.push(second);
    const from = Math.max(switchedAt, normal[0].t - SAMPLE_MS);
    if (second.t - from >= confirm * 1000 - SAMPLE_EARLY_MS) return { settledAt: from, waitedFor, last };
  }
  return { settledAt: null, waitedFor, last };
}

export async function drive(list, switches, state, record, stopped = () => false, limitSeconds = () => undefined, secondsNotNormal = null) {
  const names = Object.keys(switches);
  const operate = async (name, on) => {
    const startedAt = Date.now();
    let error = null;
    let unfinished = null;
    state[name] = on;
    const end = startedAt + (limitSeconds({ [name]: on }, { ...state }) ?? CHANGE_FINISH_SECONDS) * 1000;
    try {
      await (on ? switches[name].on() : switches[name].off());
      if ((await waitUntil(async () => (await switches[name].isOn()) === on, end)) !== true) {
        unfinished = `${name} is still ${on ? 'off' : 'on'}`;
      } else if (switches[name].works) {
        const seen = await waitUntil(() => switches[name].works(on), end);
        if (seen !== true) {
          unfinished = `${name} is ${on ? 'on' : 'off'} and does not work` + (typeof seen === 'string' ? `: ${seen}` : '');
        }
      }
    } catch (e) {
      error = e.message;
    }
    const seconds = (Date.now() - startedAt) / 1000;
    return { change: { [name]: on }, state: { ...state }, startedAt, seconds, error,
      ...(unfinished ? { unfinished } : error ? {} : { switchSeconds: seconds }) };
  };
  for (const step of list) {
    const turnOff = names.filter(name => state[name] && !step.state[name]).reverse();
    const turnOn = names.filter(name => !state[name] && step.state[name]);
    for (const name of [...turnOff, ...turnOn]) {
      const on = turnOn.includes(name);
      if (Boolean(state[name]) === on) continue;
      const row = await operate(name, on);
      if (row.error || row.unfinished) {
        record(row);
        if (row.error) return false;
        continue;
      }
      const switchedAt = row.startedAt + row.switchSeconds * 1000;
      let from = switchedAt;
      for (const other of on ? names.filter(other => state[other] && switches[name].ends?.includes(other)).reverse() : []) {
        const ended = await operate(other, false);
        record({ ...ended, endedBy: name });
        if (ended.error) {
          record(row);
          return false;
        }
        from = Date.now();
      }
      if (secondsNotNormal) {
        const capAt = from + SETTLE_CAP_SECONDS * 1000;
        let seen;
        for (;;) {
          seen = settledAt(await secondsNotNormal({ t: switchedAt, ...row }), row.startedAt, from);
          if (seen.settledAt !== null || Date.now() >= capAt) break;
          if (stopped()) {
            record(row);
            return false;
          }
          await sleep(250);
        }
        if (Object.keys(seen.waitedFor).length) row.waitedFor = seen.waitedFor;
        if (seen.settledAt === null) {
          row.seconds = (Date.now() - row.startedAt) / 1000;
          row.unsettled = seen.last ?? 'the recording has no seconds after the switch';
        } else {
          row.seconds = (seen.settledAt - row.startedAt) / 1000;
        }
      }
      record(row);
    }
    for (let held = 0; held < step.holdSeconds; held++) {
      if (stopped()) return false;
      await sleep(1000);
    }
  }
  return true;
}

export function withoutVariables(list, names) {
  return list.filter(step => !names.some(name => step.state[name]));
}

function stripVariable(list, name) {
  return list.map(step => {
    if (!step.state[name]) return step;
    const state = { ...step.state };
    delete state[name];
    return { ...step, state };
  });
}

// Chrome shares the camera and the microphone only with a secure page. Over
// HTTP, the browser treats only the Mini's LAN origin as secure, and Tailscale
// and WireGuard move the page to the Mini's address in the VPN.
export function overHttp(list) {
  return stripVariable(list, 'https').map(step => {
    if (!step.state.tailscale && !step.state.wireguard) return step;
    const { camera, microphone, ...state } = step.state;
    return { ...step, state };
  });
}

export function validateList(list, variables) {
  if (!Array.isArray(list) || list.length === 0) throw new Error('the list has no states');
  list.forEach((step, index) => {
    const unknown = Object.keys(step.state ?? {}).filter(name => !variables.includes(name));
    if (!step.state || unknown.length) throw new Error(`state ${index + 1}: unknown variable ${unknown.join(', ') || '(no state)'}`);
    if (!(step.holdSeconds >= 0)) throw new Error(`state ${index + 1}: holdSeconds is missing`);
  });
}
