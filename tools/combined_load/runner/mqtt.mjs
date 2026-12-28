import { startMqttBroker } from './mqtt_broker.mjs';

export const BASE_TOPIC = 'combined-load';

export function mqttSwitch({ rpc, address, start = startMqttBroker }) {
  let broker = null;
  let before = null;
  let deviceId = null;
  let since = null;
  const newest = suffix => broker?.messages(`${BASE_TOPIC}/${deviceId}/${suffix}`).findLast(message => message.origin === 'client');
  const connected = () => Boolean(broker?.subscriptions(`jetkvm-${deviceId}`));
  return {
    on: async () => {
      deviceId = await rpc('getDeviceID');
      broker = await start({ host: address, secure: true });
      before = await rpc('getMqttSettings');
      since = Date.now();
      await rpc('setMqttSettings', { settings: { ...before, enabled: true, broker: address, port: broker.port,
        base_topic: BASE_TOPIC, use_tls: true, tls_insecure: true, enable_ha_discovery: true } }, 30_000);
    },
    off: async () => {
      if (before) await rpc('setMqttSettings', { settings: before }, 30_000);
      before = null;
      since = null;
      await broker?.close();
      broker = null;
    },
    isOn: connected,
    works: async on => {
      if (!on) return true;
      if (!newest('video/state')) return 'the broker has no video/state message of the JetKVM';
      return true;
    },
    sample: () => {
      const said = newest('video/state');
      let video = null;
      try {
        video = said ? Object(JSON.parse(said.payload)) : null;
      } catch {
        video = {};
      }
      return { since, connected: connected(), connectedAt: broker?.connectedAt(`jetkvm-${deviceId}`) ?? null, statusAt: newest('status')?.at ?? null, videoAt: said?.at ?? null, video };
    },
  };
}
