import { useEffect, useRef, useSyncExternalStore } from "react";

import { isMac, isWindows } from "@/utils";
import { keepPictureSchedule } from "@/webrtc/pictureSchedule";
import { useRTCStore, useVideoStore } from "@hooks/stores";
import { useJsonRpc } from "@hooks/useJsonRpc";

const subscribeVisibility = (changed: () => void) => {
  document.addEventListener("visibilitychange", changed);
  return () => document.removeEventListener("visibilitychange", changed);
};
const pageVisible = () => document.visibilityState === "visible";

const platform = isMac() ? "mac" : isWindows() ? "windows" : "other";

/**
 * Steers when OS Services captures, so that the pictures fit this screen.
 * restartVideo gives the video element its source again: Chrome takes the
 * playout delay of the hardware capture's video only then.
 */
export default function usePictureSchedule(restartVideo: () => void) {
  const { send } = useJsonRpc();
  const peerConnection = useRTCStore(state => state.peerConnection);
  const offered = useVideoStore(state => state.osServices.videoSchedule === true);
  const visible = useSyncExternalStore(subscribeVisibility, pageVisible);
  const calls = useRef<{ send: typeof send; last: Promise<void> }>(null);

  useEffect(
    function schedulePictures() {
      const receiver = peerConnection?.getReceivers().find(r => r.track.kind === "video");
      if (!receiver || !offered || !visible) return;
      const abort = new AbortController();
      if (calls.current?.send !== send) calls.current = { send, last: Promise.resolve() };
      const queue = calls.current;
      const steer = (periodUs: number, shiftUs: number) => {
        queue.last = queue.last.then(
          () =>
            new Promise(resolve => {
              void send("setVideoSchedule", { periodUs, shiftUs }, () => resolve()).then(sent => {
                if (!sent) resolve();
              });
            }),
        );
      };
      void keepPictureSchedule(receiver, steer, abort.signal, platform);
      return () => {
        abort.abort();
        steer(0, 0);
      };
    },
    [peerConnection, offered, visible, send],
  );

  const source = useVideoStore(state => state.videoSource);
  const lastSource = useRef(source);
  useEffect(
    function restartForHardwareCapture() {
      const switched = lastSource.current !== source;
      lastSource.current = source;
      if (switched && source === "physical") restartVideo();
    },
    [source, restartVideo],
  );
}
