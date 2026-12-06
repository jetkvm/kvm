import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { afterEach, test } from "node:test";

const require = createRequire(new URL("../package.json", import.meta.url));
const ts = require("typescript");
const source = readFileSync(new URL("../src/hooks/useHostMedia.ts", import.meta.url), "utf8")
  .replace('from "zustand"', `from "${import.meta.resolve("zustand")}"`)
  .replace("import.meta.env.MODE", '"test"');
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 },
});
const { useHostMediaStore } = await import(
  `data:text/javascript;base64,${Buffer.from(outputText).toString("base64")}`
);
const requests = [];
Object.defineProperty(globalThis.navigator, "mediaDevices", {
  value: {
    getUserMedia: () => new Promise(resolve => requests.push(resolve)),
  },
});
globalThis.document = { createElement: () => ({ play: () => Promise.resolve() }) };
console.error = () => {};

function stream() {
  const track = {
    stopped: false,
    stop() {
      this.stopped = true;
    },
    getSettings: () => ({}),
    addEventListener() {},
  };
  return {
    track,
    getTracks: () => [track],
    getAudioTracks: () => [track],
    getVideoTracks: () => [track],
  };
}

function sender(replaceTrack = () => Promise.resolve()) {
  const tracks = [];
  return {
    tracks,
    replaceTrack(track) {
      tracks.push(track);
      return replaceTrack(track);
    },
  };
}

function peer(createDataChannel = () => ({ readyState: "connecting", close() {} })) {
  const channels = [];
  return {
    channels,
    createDataChannel(label) {
      const channel = createDataChannel(label);
      channels.push(channel);
      return channel;
    },
  };
}

async function granted(media) {
  requests.shift()(media);
  await new Promise(resolve => setTimeout(resolve, 0));
}

afterEach(() => {
  useHostMediaStore.getState().setAudioSender(null);
  useHostMediaStore.getState().stopAll();
  useHostMediaStore.setState({ cameraError: null, microphoneError: null });
  requests.length = 0;
});

test("a microphone granted after Stop is stopped and not sent", async () => {
  const audio = sender();
  const store = useHostMediaStore.getState();
  store.setAudioSender(audio);
  const first = stream();
  const sharing = store.startMicrophone();
  await granted(first);
  await sharing;

  const second = stream();
  const switching = store.startMicrophone("other");
  store.stopMicrophone();
  await granted(second);
  await switching;

  assert.equal(second.track.stopped, true);
  assert.equal(useHostMediaStore.getState().microphone, null);
  assert.deepEqual(audio.tracks, [first.track, null]);
});

test("a microphone the session cannot send is stopped", async () => {
  const store = useHostMediaStore.getState();
  store.setAudioSender(
    sender(() => Promise.reject(new DOMException("closed", "InvalidStateError"))),
  );
  const media = stream();
  const sharing = store.startMicrophone();
  await granted(media);
  await sharing;

  assert.equal(media.track.stopped, true);
  assert.equal(useHostMediaStore.getState().microphone, null);
  assert.equal(useHostMediaStore.getState().microphoneError, "failed");
});

test("the earlier of two camera shares is stopped", async () => {
  const pc = peer();
  const store = useHostMediaStore.getState();
  const first = stream();
  const second = stream();
  const firstShare = store.startCamera(pc);
  const secondShare = store.startCamera(pc);
  requests[1](second);
  await secondShare;
  requests[0](first);
  await firstShare;

  assert.equal(first.track.stopped, true);
  assert.equal(second.track.stopped, false);
  assert.equal(useHostMediaStore.getState().camera.media, second);
  assert.equal(pc.channels.length, 1);
});

test("a camera the session cannot carry is stopped", async () => {
  const pc = peer(() => {
    throw new DOMException("closed", "InvalidStateError");
  });
  const media = stream();
  const sharing = useHostMediaStore.getState().startCamera(pc);
  await granted(media);
  await sharing;

  assert.equal(media.track.stopped, true);
  assert.equal(useHostMediaStore.getState().camera, null);
  assert.equal(useHostMediaStore.getState().cameraError, "failed");
});
