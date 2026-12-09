import { useCallback, useEffect, useRef, useState } from "react";

import { useRTCStore } from "@hooks/stores";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { isOnDevice } from "@/main";
import { DEVICE_API } from "@/ui.config";
import { m } from "@localizations/messages.js";

const START_TIMEOUT_MS = 30_000;
const CHUNK_SIZE = 4 * 1024;
const LOW_WATER_MARK = 256 * 1024;
const HIGH_WATER_MARK = 1024 * 1024;

interface StorageUpload {
  name: string;
  percent: number;
  speed: number | null;
}

function speedMeter(start: number) {
  let lastBytes = start;
  let lastTime = Date.now();
  const history: number[] = [];
  return (bytes: number) => {
    const now = Date.now();
    const seconds = (now - lastTime) / 1000;
    if (seconds <= 0) return null;
    history.push((bytes - lastBytes) / seconds);
    if (history.length > 5) history.shift();
    lastBytes = bytes;
    lastTime = now;
    return history.reduce((a, b) => a + b, 0) / history.length;
  };
}

export function useStorageUpload(onDone: () => void) {
  const { send } = useJsonRpc();
  const [upload, setUpload] = useState<StorageUpload | null>(null);
  const [error, setError] = useState<string | null>(null);
  const attempt = useRef<AbortController | null>(null);

  const cancel = useCallback(() => {
    attempt.current?.abort();
    attempt.current = null;
    setUpload(null);
    onDone();
  }, [onDone]);

  useEffect(() => () => attempt.current?.abort(), []);

  const start = useCallback(
    (file: File) => {
      attempt.current?.abort();
      const controller = new AbortController();
      attempt.current = controller;
      const { signal } = controller;

      const fail = (message: string) => {
        if (signal.aborted) return;
        controller.abort();
        setUpload(null);
        setError(message);
      };
      const progress = (bytes: number, speed: number | null) =>
        setUpload(
          current =>
            current && {
              ...current,
              percent: (bytes / file.size) * 100,
              speed: speed ?? current.speed,
            },
        );
      const finish = () => {
        if (signal.aborted) return;
        attempt.current = null;
        setUpload(null);
        onDone();
      };

      const overHttp = (alreadyUploaded: number, uploadId: string) => {
        const xhr = new XMLHttpRequest();
        xhr.open("POST", `${DEVICE_API}/storage/upload?uploadId=${encodeURIComponent(uploadId)}`);
        signal.addEventListener("abort", () => xhr.abort());
        const meter = speedMeter(alreadyUploaded);
        xhr.upload.onprogress = event => {
          if (!event.lengthComputable) return;
          const bytes = alreadyUploaded + event.loaded;
          progress(bytes, meter(bytes));
        };
        xhr.onload = () => (xhr.status === 200 ? finish() : fail(xhr.statusText));
        xhr.onerror = () => fail(xhr.statusText);
        xhr.send(file.slice(alreadyUploaded));
      };

      const overWebRtc = (alreadyUploaded: number, label: string) => {
        const channel = useRTCStore.getState().peerConnection?.createDataChannel(label);
        if (!channel) {
          fail(m.mount_upload_failed_datachannel());
          return;
        }
        signal.addEventListener("abort", () => {
          channel.onopen = null;
          channel.onerror = null;
          channel.onmessage = null;
          channel.onbufferedamountlow = null;
          channel.onclose = null;
          channel.close();
        });
        channel.bufferedAmountLowThreshold = LOW_WATER_MARK;
        const meter = speedMeter(alreadyUploaded);
        channel.onmessage = event => {
          try {
            const { AlreadyUploadedBytes } = JSON.parse(event.data as string) as {
              AlreadyUploadedBytes: number;
            };
            progress(AlreadyUploadedBytes, meter(AlreadyUploadedBytes));
          } catch (parseError) {
            console.error("Error processing upload progress:", parseError);
          }
        };
        channel.onerror = event =>
          fail(
            m.mount_upload_failed_rtc({
              error: (event as RTCErrorEvent).error?.message ?? event.type,
            }),
          );
        channel.onopen = () => {
          let paused = false;
          let offset = alreadyUploaded;
          channel.onclose = () =>
            offset >= file.size ? finish() : fail(m.mount_upload_failed_rtc({ error: "closed" }));
          const sendNext = () => {
            if (signal.aborted || paused) return;
            if (offset >= file.size) {
              if (offset === alreadyUploaded) channel.close();
              return;
            }
            void file
              .slice(offset, offset + CHUNK_SIZE)
              .arrayBuffer()
              .then(buffer => {
                if (signal.aborted) return;
                try {
                  channel.send(buffer);
                } catch (sendError) {
                  fail(m.mount_upload_failed_rtc({ error: String(sendError) }));
                  return;
                }
                if (channel.bufferedAmount >= HIGH_WATER_MARK) paused = true;
                offset += buffer.byteLength;
                sendNext();
              });
          };
          channel.onbufferedamountlow = () => {
            paused = false;
            sendNext();
          };
          sendNext();
        };
      };

      setError(null);
      setUpload({ name: file.name, percent: 0, speed: null });
      const startTimeout = window.setTimeout(
        () => fail("Timed out waiting to start the storage upload"),
        START_TIMEOUT_MS,
      );
      send(
        "startStorageFileUpload",
        { filename: file.name, size: file.size },
        (resp: JsonRpcResponse) => {
          window.clearTimeout(startTimeout);
          if (signal.aborted) return;
          if ("error" in resp) {
            fail(resp.error.data || resp.error.message);
            return;
          }
          const { alreadyUploadedBytes, dataChannel } = (resp.result ?? {}) as {
            alreadyUploadedBytes?: unknown;
            dataChannel?: unknown;
          };
          if (
            typeof alreadyUploadedBytes !== "number" ||
            !Number.isSafeInteger(alreadyUploadedBytes) ||
            alreadyUploadedBytes < 0 ||
            alreadyUploadedBytes > file.size ||
            typeof dataChannel !== "string" ||
            dataChannel.length === 0
          ) {
            fail("Invalid response from device");
            return;
          }
          progress(alreadyUploadedBytes, null);
          if (isOnDevice) overHttp(alreadyUploadedBytes, dataChannel);
          else overWebRtc(alreadyUploadedBytes, dataChannel);
        },
      );
    },
    [onDone, send],
  );

  return { upload, error, setError, start, cancel };
}
