type Clip = [offset: number, duration: number];

export interface KeySound {
  url: string;
  volume: number;
  down: Clip[];
  up: Clip[];
}

const wideKeys = new Set(["Space", "Enter", "Backspace", "ShiftLeft", "ShiftRight"]);

let context: AudioContext | null = null;
const buffers = new Map<string, Promise<AudioBuffer>>();
const lastClip = new Map<string, number>();

function load(audio: AudioContext, url: string) {
  let buffer = buffers.get(url);
  if (!buffer) {
    buffer = fetch(url)
      .then(response => response.arrayBuffer())
      .then(data => audio.decodeAudioData(data));
    buffer.catch(() => buffers.delete(url));
    buffers.set(url, buffer);
  }
  return buffer;
}

export function prepareKeySound(sound: KeySound) {
  context ??= new AudioContext();
  void load(context, sound.url).catch(() => undefined);
}

export function playKeySound(sound: KeySound, phase: "down" | "up", code: string) {
  context ??= new AudioContext();
  const audio = context;
  if (audio.state === "suspended") void audio.resume();
  const clips = sound[phase];
  const previous = lastClip.get(phase);
  let index = Math.floor(Math.random() * clips.length);
  if (index === previous) index = (index + 1) % clips.length;
  lastClip.set(phase, index);
  const [offset, duration] = clips[index];
  load(audio, sound.url)
    .then(buffer => {
      const source = audio.createBufferSource();
      source.buffer = buffer;
      source.playbackRate.value = (wideKeys.has(code) ? 0.93 : 1) * (0.98 + Math.random() * 0.04);
      const gain = audio.createGain();
      gain.gain.value = sound.volume * (0.85 + Math.random() * 0.3);
      source.connect(gain).connect(audio.destination);
      source.start(0, offset, duration);
    })
    .catch(() => undefined);
}
