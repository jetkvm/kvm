export const SERVICE_VIDEO = { capture_display: '', resolution: '2560x1440', display_mode: 'extend', adaptation: '' };

export const STORED_SETTINGS = {
  streamQualityFactor: async rpc => ({
    found: await rpc('getStreamQualityFactor'),
    standard: 1,
    restore: () => rpc('setStreamQualityFactor', { factor: 1 }),
  }),
  edid: async rpc => {
    const presets = await rpc('getEDIDPresets');
    const edid = String(await rpc('getEDID')).toLowerCase();
    return { found: presets.find(preset => preset.edid.toLowerCase() === edid)?.name ?? 'custom', standard: presets[0].name };
  },
  hostDisplayIdle: async rpc => ({
    found: (await rpc('getHostDisplayIdleMode')).enabled,
    standard: false,
    restore: () => rpc('setHostDisplayIdleMode', { enabled: false }),
  }),
  videoSleepSeconds: async rpc => {
    const mode = await rpc('getVideoSleepMode');
    return {
      found: mode.duration,
      standard: -1,
      restore: mode.supported ? () => rpc('setVideoSleepMode', { duration: -1 }) : undefined,
    };
  },
  osServicesVideo: async rpc => {
    const stored = await rpc('getOsServicesSettings');
    return {
      found: { capture_display: stored.capture_display ?? '', resolution: stored.resolution, display_mode: stored.display_mode, adaptation: stored.adaptation ?? '' },
      standard: SERVICE_VIDEO,
      restore: () => rpc('setOsServicesSettings', { settings: SERVICE_VIDEO }),
    };
  },
  mouseJiggler: async rpc => ({
    found: await rpc('getJigglerState'),
    standard: false,
    restore: () => rpc('setJigglerState', { enabled: false }),
  }),
  mqtt: async rpc => ({
    found: (await rpc('getMqttSettings')).enabled,
    standard: false,
    restore: async () => rpc('setMqttSettings', { settings: { ...await rpc('getMqttSettings'), enabled: false } }),
  }),
  automaticUpdates: async rpc => ({
    found: await rpc('getAutoUpdateState'),
    standard: false,
    restore: () => rpc('setAutoUpdateState', { enabled: false }),
  }),
};

const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);

export async function setDefaults(rpc, { settings = STORED_SETTINGS, waitMs = 10_000, sleep = ms => new Promise(resolve => setTimeout(resolve, ms)) } = {}) {
  const row = {};
  for (const [name, read] of Object.entries(settings)) {
    let stored;
    try {
      stored = await read(rpc);
    } catch (error) {
      if (!/Method not found/.test(error.message)) throw new Error(`the JetKVM's stored ${name} cannot be read: ${error.message}`);
      row[name] = { missing: error.message };
      continue;
    }
    if (same(stored.found, stored.standard)) {
      row[name] = { found: stored.found };
      continue;
    }
    row[name] = { found: stored.found, default: stored.standard, set: Boolean(stored.restore) };
    if (!stored.restore) continue;
    await stored.restore();
    const end = Date.now() + waitMs;
    for (;;) {
      const now = await read(rpc).catch(() => null);
      if (now && same(now.found, now.standard)) break;
      if (Date.now() >= end) throw new Error(`the JetKVM keeps ${name} at ${JSON.stringify(now?.found)} and does not take the default, ${JSON.stringify(stored.standard)}`);
      await sleep(250);
    }
  }
  return row;
}

export function settingLines(settings = {}) {
  return Object.entries(settings).filter(([, entry]) => 'default' in entry).map(([name, entry]) => (
    entry.set ? `${name} was ${JSON.stringify(entry.found)} on the JetKVM; the run set the default, ${JSON.stringify(entry.default)}`
      : `${name} is ${JSON.stringify(entry.found)} on the JetKVM, not the default, ${JSON.stringify(entry.default)}; the run does not change it`));
}
