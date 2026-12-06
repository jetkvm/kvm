import { useCallback, useRef } from "react";

import {
  KeyboardLedStateMessage,
  KeyboardMacroStateMessage,
  KeyboardMacroStep,
  KeysDownStateMessage,
} from "@/hooks/hidRpc";
import { hidKeyBufferSize, useHidStore, useRTCStore } from "@/hooks/stores";
import { useHidRpc } from "@/hooks/useHidRpc";
import { keys, modifiers } from "@/keyboardMappings";

const MACRO_RESET_KEYBOARD_STATE = {
  keys: new Array(hidKeyBufferSize).fill(0),
  modifier: 0,
  delay: 0,
};

// Extra time a chunk may take beyond the sum of its step delays before the
// operation is stopped. A missing acknowledgement must not truncate a chunk.
const MACRO_CHUNK_GRACE_MS = 2000;

const TEXT_CHUNK_CHARS = 512;
const KEY_PRESS_MS = 20;
const TYPE_DELAY_MS = 20;

interface DeviceChunk {
  ms: number;
  send: () => void;
}

// All hook instances share the device's single macro runner, including after
// a paste popover unmounts. Replacements wait for the previous chunk to stop.
let remoteMacro: { controller: AbortController; done: Promise<void> } | null = null;
let macroChunk: { channel: RTCDataChannel; onState: (running: boolean) => void } | null = null;

export interface MacroStep {
  keys: string[] | null;
  modifiers: string[] | null;
  delay: number;
}

export type MacroSteps = MacroStep[];

export default function useKeyboard() {
  const rpcHidChannel = useRTCStore(state => state.rpcHidChannel);
  const setKeysDownState = useHidStore(state => state.setKeysDownState);
  const setKeyboardLedState = useHidStore(state => state.setKeyboardLedState);
  const setPasteModeEnabled = useHidStore(state => state.setPasteModeEnabled);

  // Keepalive timer management
  const keepAliveTimerRef = useRef<number | null>(null);
  const heldKeysRef = useRef<Set<number>>(new Set());

  // HidRPC is a binary format for exchanging keyboard and mouse events
  const {
    reportKeyboardEvent: sendKeyboardEventHidRpc,
    reportKeypressEvent: sendKeypressEventHidRpc,
    reportKeyboardMacroEvent: sendKeyboardMacroEventHidRpc,
    reportTypeText: sendTypeTextHidRpc,
    cancelOngoingKeyboardMacro: cancelOngoingKeyboardMacroHidRpc,
    reportKeypressKeepAlive: sendKeypressKeepAliveHidRpc,
    rpcHidReady,
  } = useHidRpc(message => {
    switch (message.constructor) {
      case KeysDownStateMessage:
        setKeysDownState((message as KeysDownStateMessage).keysDownState);
        break;
      case KeyboardLedStateMessage:
        setKeyboardLedState((message as KeyboardLedStateMessage).keyboardLedState);
        break;
      case KeyboardMacroStateMessage: {
        const { state } = message as KeyboardMacroStateMessage;
        if (macroChunk?.channel === rpcHidChannel) macroChunk.onState(state);
        if (!state && remoteMacro) break;
        setPasteModeEnabled(state);
        break;
      }
      default:
        break;
    }
  });

  // Ref ensures the setInterval closure always calls the latest send function,
  // even after WebRTC reconnection produces a new rpcHidChannel.
  const sendKeepAliveRef = useRef(sendKeypressKeepAliveHidRpc);
  sendKeepAliveRef.current = sendKeypressKeepAliveHidRpc;

  const KEEPALIVE_INTERVAL = 50;

  const cancelKeepAlive = useCallback(() => {
    if (keepAliveTimerRef.current) {
      clearInterval(keepAliveTimerRef.current);
      keepAliveTimerRef.current = null;
    }
  }, []);

  const scheduleKeepAlive = useCallback(() => {
    // Clears existing keepalive timer
    cancelKeepAlive();

    keepAliveTimerRef.current = setInterval(() => {
      sendKeepAliveRef.current();
    }, KEEPALIVE_INTERVAL);
  }, [cancelKeepAlive]);

  // Test hook: pause keepalives while preserving the held-key set.
  const pauseKeepAlive = useCallback(
    (ms: number) => {
      cancelKeepAlive();
      window.setTimeout(() => {
        if (heldKeysRef.current.size > 0) {
          scheduleKeepAlive();
        }
      }, ms);
    },
    [cancelKeepAlive, scheduleKeepAlive],
  );

  // resetKeyboardState is used to reset the keyboard state to no keys pressed and no modifiers.
  // This is useful for macros, in case of client-side rollover, and when the browser loses focus
  const resetKeyboardState = useCallback(async () => {
    // Cancel keepalive since we're resetting the keyboard state
    cancelKeepAlive();
    heldKeysRef.current.clear();
    const { keys, modifier } = MACRO_RESET_KEYBOARD_STATE;
    sendKeyboardEventHidRpc(keys, modifier);
  }, [sendKeyboardEventHidRpc, cancelKeepAlive]);

  const releaseHeldKeys = useCallback(() => {
    if (heldKeysRef.current.size > 0) void resetKeyboardState();
  }, [resetKeyboardState]);

  const sendKeypress = useCallback(
    (key: number, press: boolean) => {
      if (press) {
        heldKeysRef.current.add(key);
      } else {
        heldKeysRef.current.delete(key);
      }

      sendKeypressEventHidRpc(key, press);

      if (heldKeysRef.current.size > 0) {
        // Start keepalive if not already running. Don't restart an existing
        // interval — key-repeat events fire faster (~33ms) than the keepalive
        // period (50ms), so cancel+restart would prevent the tick from ever
        // firing, starving the device-side auto-release extension (issue #1386).
        if (!keepAliveTimerRef.current) {
          scheduleKeepAlive();
        }
      } else {
        cancelKeepAlive();
      }
    },
    [sendKeypressEventHidRpc, scheduleKeepAlive, cancelKeepAlive],
  );

  const handleKeyPress = useCallback(
    async (key: number, press: boolean) => {
      if (!rpcHidReady || !key) return;
      sendKeypress(key, press);
    },
    [rpcHidReady, sendKeypress],
  );

  // Cleanup function to cancel keepalive timer
  const cleanup = useCallback(() => {
    cancelKeepAlive();
  }, [cancelKeepAlive]);

  const runOnDevice = useCallback(
    async (chunks: DeviceChunk[]) => {
      if (!rpcHidChannel || rpcHidChannel.readyState !== "open" || !chunks.length) return;
      const channel = rpcHidChannel;
      const previous = remoteMacro;
      const ac = new AbortController();
      let release!: () => void;
      const run = {
        controller: ac,
        done: new Promise<void>(resolve => {
          release = resolve;
        }),
      };
      remoteMacro = run;
      previous?.controller.abort();

      const onClose = () => ac.abort();
      channel.addEventListener("close", onClose);
      try {
        await previous?.done;
        for (const chunk of chunks) {
          if (ac.signal.aborted || channel.readyState !== "open") return;

          await new Promise<void>((resolve, reject) => {
            let started = false;
            const waiter = {
              channel,
              onState: (running: boolean) => {
                if (running && !started) {
                  started = true;
                  if (ac.signal.aborted) cancelOngoingKeyboardMacroHidRpc();
                } else if (!running && started) {
                  finish();
                }
              },
            };
            const finish = (error?: Error) => {
              clearTimeout(timer);
              ac.signal.removeEventListener("abort", onAbort);
              channel.removeEventListener("close", onChannelClose);
              if (macroChunk === waiter) macroChunk = null;
              if (error) reject(error);
              else resolve();
            };
            const onChannelClose = () => finish();
            // Wait for the finish acknowledgement even after cancellation,
            // so it cannot acknowledge a replacement's first chunk.
            const onAbort = () => {
              if (channel.readyState !== "open") finish();
              else if (started) cancelOngoingKeyboardMacroHidRpc();
            };
            const timer = setTimeout(() => {
              // A missing finish cannot safely hand ownership to another
              // macro on this channel. Reconnection provides a fresh one.
              finish(new Error("Timed out waiting for keyboard macro completion"));
              channel.close();
            }, chunk.ms + MACRO_CHUNK_GRACE_MS);
            ac.signal.addEventListener("abort", onAbort);
            channel.addEventListener("close", onChannelClose);
            macroChunk = waiter;
            try {
              chunk.send();
            } catch (error) {
              finish(error instanceof Error ? error : new Error(String(error)));
            }
          });
        }
      } finally {
        channel.removeEventListener("close", onClose);
        release();
        if (remoteMacro === run) {
          remoteMacro = null;
          setPasteModeEnabled(false);
        }
      }
    },
    [rpcHidChannel, cancelOngoingKeyboardMacroHidRpc, setPasteModeEnabled],
  );

  const executeMacro = useCallback(
    async (steps: MacroSteps) => {
      const macro: KeyboardMacroStep[] = [];
      for (const step of steps) {
        const keyValues = (step.keys || []).map(key => keys[key]).filter(Boolean);
        const modifierMask = (step.modifiers || [])
          .map(mod => modifiers[mod])
          .reduce((acc, val) => acc + val, 0);
        if (keyValues.length > 0 || modifierMask > 0) {
          macro.push({ keys: keyValues, modifier: modifierMask, delay: KEY_PRESS_MS });
          macro.push({ ...MACRO_RESET_KEYBOARD_STATE, delay: step.delay || 100 });
        }
      }
      return runOnDevice([
        {
          ms: macro.reduce((sum, step) => sum + step.delay, 0),
          send: () => sendKeyboardMacroEventHidRpc(macro),
        },
      ]);
    },
    [runOnDevice, sendKeyboardMacroEventHidRpc],
  );

  const pasteText = useCallback(
    async (text: string, delay: number) => {
      const chars = Array.from(text);
      const chunks: DeviceChunk[] = [];
      for (let i = 0; i < chars.length; i += TEXT_CHUNK_CHARS) {
        const piece = chars.slice(i, i + TEXT_CHUNK_CHARS);
        const text = piece.join("");
        chunks.push({
          ms: piece.length * 2 * (KEY_PRESS_MS + (delay || 100)),
          send: () => sendTypeTextHidRpc(text, delay, true),
        });
      }
      return runOnDevice(chunks);
    },
    [runOnDevice, sendTypeTextHidRpc],
  );

  const typeText = useCallback(
    (text: string) => {
      if (rpcHidReady) sendTypeTextHidRpc(text, TYPE_DELAY_MS, false);
    },
    [rpcHidReady, sendTypeTextHidRpc],
  );

  const cancelExecuteMacro = useCallback(async () => {
    if (remoteMacro) return remoteMacro.controller.abort();
    cancelOngoingKeyboardMacroHidRpc();
  }, [cancelOngoingKeyboardMacroHidRpc]);

  return {
    handleKeyPress,
    resetKeyboardState,
    releaseHeldKeys,
    executeMacro,
    pasteText,
    typeText,
    cleanup,
    cancelExecuteMacro,
    pauseKeepAlive,
  };
}
