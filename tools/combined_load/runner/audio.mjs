const BEEP_PERIOD_MS = 1000;

export const MICROPHONE_TONE_HZ = 440;
export const MICROPHONE_TONE_AMPLITUDE = 0.25;

export function toneWav(hz, seconds, amplitude, rate = 48000) {
  const samples = Math.round(rate * seconds);
  const wav = Buffer.alloc(44 + samples * 2);
  wav.write('RIFF', 0);
  wav.writeUInt32LE(36 + samples * 2, 4);
  wav.write('WAVEfmt ', 8);
  wav.writeUInt32LE(16, 16);
  wav.writeUInt16LE(1, 20);
  wav.writeUInt16LE(1, 22);
  wav.writeUInt32LE(rate, 24);
  wav.writeUInt32LE(rate * 2, 28);
  wav.writeUInt16LE(2, 32);
  wav.writeUInt16LE(16, 34);
  wav.write('data', 36);
  wav.writeUInt32LE(samples * 2, 40);
  for (let i = 0; i < samples; i++) wav.writeInt16LE(Math.round(32767 * amplitude * Math.sin(2 * Math.PI * hz * i / rate)), 44 + i * 2);
  return wav;
}

export function beepDetector(sampleRate) {
  const block = Math.round(sampleRate * 0.005);
  const quietBlocks = 60;
  const coefficient = 2 * Math.cos(2 * Math.PI * 1000 / sampleRate);
  let s1 = 0;
  let s2 = 0;
  let energy = 0;
  let filled = 0;
  let index = 0;
  let sinceBeep = quietBlocks;
  return samples => {
    const starts = [];
    for (let i = 0; i < samples.length; i++) {
      const x = samples[i];
      const s0 = x + coefficient * s1 - s2;
      s2 = s1;
      s1 = s0;
      energy += x * x;
      index++;
      if (++filled < block) continue;
      const amplitude = 2 * Math.sqrt(Math.max(0, s1 * s1 + s2 * s2 - coefficient * s1 * s2)) / block;
      const rms = Math.sqrt(energy / block);
      if (rms > 1e-4 && amplitude >= rms) {
        if (sinceBeep >= quietBlocks) starts.push(index - block);
        sinceBeep = 0;
      } else {
        sinceBeep++;
      }
      s1 = s2 = energy = filled = 0;
    }
    return starts;
  };
}

const TONE_WINDOW = 4096;
const TONE_EVERY = 4;

export function toneFinder(sampleRate, size = TONE_WINDOW, every = TONE_EVERY) {
  const window = new Float32Array(size);
  let filled = 0;
  let windows = 0;
  const first = Math.ceil(50 * size / sampleRate);
  const last = Math.floor(2000 * size / sampleRate);
  const strongest = () => {
    let energy = 0;
    for (let i = 0; i < size; i++) energy += window[i] * window[i];
    if (Math.sqrt(energy / size) <= 1e-4) return null;
    let best = first;
    let power = -1;
    for (let bin = first; bin <= last; bin++) {
      const coefficient = 2 * Math.cos(2 * Math.PI * bin / size);
      let s1 = 0;
      let s2 = 0;
      for (let i = 0; i < size; i++) {
        const s0 = window[i] + coefficient * s1 - s2;
        s2 = s1;
        s1 = s0;
      }
      const now = s1 * s1 + s2 * s2 - coefficient * s1 * s2;
      if (now > power) {
        power = now;
        best = bin;
      }
    }
    return best * sampleRate / size;
  };
  return samples => {
    const found = [];
    for (let i = 0; i < samples.length; i++) {
      window[filled++] = samples[i];
      if (filled < size) continue;
      filled = 0;
      if (windows++ % every === 0) found.push(strongest());
    }
    return found;
  };
}

export const playsTrack = (elements, track) => elements.some(element =>
  !element.paused && !element.muted && Boolean(element.srcObject?.getAudioTracks?.().includes(track)));

export const hear = async (makeDetector, played, take, makeTone) => {
  const pc = window.__kvmTestHooks?._getPeerConnection?.();
  const track = pc?.getReceivers().map(receiver => receiver.track).find(candidate => candidate?.kind === 'audio');
  if (!track) return null;
  let heard = window.__combinedLoadAudio;
  if (heard?.track !== track) {
    heard?.close();
    const stream = new MediaStream([track]);
    const element = new Audio();
    element.srcObject = stream;
    element.play().catch(() => undefined);
    const context = new AudioContext();
    const source = context.createMediaStreamSource(stream);
    const tap = context.createScriptProcessor(1024, 1, 1);
    const detect = makeDetector(context.sampleRate);
    const tone = makeTone(context.sampleRate);
    const state = heard = window.__combinedLoadAudio = {
      track, element, beeps: [], tones: [], zero: null, given: 0, calls: [],
      close: () => {
        element.srcObject = null;
        context.close().catch(() => undefined);
      },
    };
    const ms = samples => samples * 1000 / context.sampleRate;
    tap.onaudioprocess = event => {
      const input = event.inputBuffer.getChannelData(0);
      const now = performance.timeOrigin + performance.now();
      state.zero ??= event.playbackTime;
      const end = (event.playbackTime - state.zero) * 1000 + ms(input.length);
      state.calls.push({ at: now, first: now - end });
      while (now - state.calls[0].at > 10_000) state.calls.shift();
      state.tones.push(...tone(input).filter(hz => hz !== null));
      const starts = detect(input);
      state.given += input.length;
      if (starts.length === 0) return;
      const first = Math.min(...state.calls.map(call => call.first));
      for (const start of starts) state.beeps.push(first + end - ms(state.given - start));
    };
    source.connect(tap);
    tap.connect(context.destination);
  }
  heard.element.muted = played([...document.querySelectorAll('audio, video')], track);
  let report = null;
  (await pc.getStats()).forEach(entry => {
    if (entry.type === 'inbound-rtp' && entry.kind === 'audio') report = entry;
  });
  if (!report) return null;
  const { packetsReceived, packetsLost, packetsDiscarded, jitter, totalSamplesReceived, concealedSamples,
    silentConcealedSamples, concealmentEvents, insertedSamplesForDeceleration, removedSamplesForAcceleration,
    totalAudioEnergy, totalSamplesDuration, jitterBufferDelay, jitterBufferEmittedCount, timestamp } = report;
  return {
    packetsReceived, packetsLost, packetsDiscarded, jitter, totalSamplesReceived, concealedSamples,
    silentConcealedSamples, concealmentEvents, insertedSamplesForDeceleration, removedSamplesForAcceleration,
    totalAudioEnergy, totalSamplesDuration, jitterBufferDelay, jitterBufferEmittedCount, timestamp,
    beeps: take ? heard.beeps.splice(0) : [],
    tones: take ? heard.tones.splice(0) : [],
  };
};

export const middleTone = tones => (tones?.length ? [...tones].sort((a, b) => a - b)[Math.floor((tones.length - 1) / 2)] : undefined);

export const hearScript = take => `(${hear})(${beepDetector}, ${playsTrack}, ${Boolean(take)}, rate => (${toneFinder})(rate, ${TONE_WINDOW}, ${TONE_EVERY}))`;

export function pageSound({ want, playing, waitMs = 5000, pollMs = 20 }) {
  let listening = false;
  const resume = () => want(listening);
  const quiet = async () => {
    if (!listening) return;
    want(false);
    const end = Date.now() + waitMs;
    while (playing() !== false) {
      if (Date.now() > end) {
        resume();
        throw new Error(`the target page has not reported its sound off after ${waitMs / 1000} s, so the Mini stays on USB`);
      }
      await new Promise(resolve => setTimeout(resolve, pollMs));
    }
  };
  return {
    turn: on => {
      listening = on;
      want(on);
    },
    quiet,
    resume,
    offUsb: async change => {
      await quiet();
      try {
        return await change();
      } finally {
        resume();
      }
    },
  };
}

export function levelBetween(now, before) {
  const energy = now?.totalAudioEnergy - before?.totalAudioEnergy;
  const seconds = now?.totalSamplesDuration - before?.totalSamplesDuration;
  if (Number.isNaN(energy) || Number.isNaN(seconds)) return undefined;
  return seconds > 0 && energy > 0 ? Math.sqrt(energy / seconds) : 0;
}

export function beepClock() {
  let ahead = Infinity;   // this machine's clock minus the host's, and the fastest report's way
  let zero = null;        // the host's clock at the page's second 0
  return {
    report: ({ seconds, clock, at }) => {
      if (typeof seconds !== 'number' || typeof clock !== 'number') return;
      ahead = Math.min(ahead, at - clock);
      zero = clock - seconds * 1000;
    },
    ahead: () => ahead,
    now: () => (zero === null ? null : { ahead, zero }),
    delayMs: heardAt => (zero === null ? null : beepDelayMs(heardAt, { ahead, zero })),
  };
}

export const beepDelayMs = (heardAt, { ahead, zero }) =>
  (((heardAt - ahead - zero) % BEEP_PERIOD_MS) + BEEP_PERIOD_MS) % BEEP_PERIOD_MS;
