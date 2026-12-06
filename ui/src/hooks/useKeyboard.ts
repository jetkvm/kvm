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

// A keyboard macro is sent to the device in chunks of this many wire steps.
// One report per paste would grow past the data channel's message size limit
// (64 KiB, about 3600 characters at 9 bytes per step and two steps per
// character), and a cancel could only take effect once the whole macro had
// been queued. Even, so a chunk never splits a press from its release.
const MACRO_CHUNK_STEPS = 128;

// Extra time a chunk may take beyond the sum of its step delays before the
// operation is stopped. A missing acknowledgement must not truncate a chunk.
const MACRO_CHUNK_GRACE_MS = 2000;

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
  const { rpcHidChannel } = useRTCStore();
  const { setKeysDownState, setKeyboardLedState, setPasteModeEnabled } = useHidStore();

  // Keepalive timer management
  const keepAliveTimerRef = useRef<number | null>(null);
  const heldKeysRef = useRef<Set<number>>(new Set());

  // HidRPC is a binary format for exchanging keyboard and mouse events
  const {
    reportKeyboardEvent: sendKeyboardEventHidRpc,
    reportKeypressEvent: sendKeypressEventHidRpc,
    reportKeyboardMacroEvent: sendKeyboardMacroEventHidRpc,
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
        const { state, isPaste } = message as KeyboardMacroStateMessage;
        if (macroChunk?.channel === rpcHidChannel) macroChunk.onState(state);
        if (!isPaste) break;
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

  // executeMacro is used to execute a macro consisting of multiple steps.
  // Each step can have multiple keys, multiple modifiers and a delay.
  // The keys and modifiers are pressed together and held for the delay duration.
  // After the delay, the keys and modifiers are released and the next step is executed.
  // If a step has no keys or modifiers, it is treated as a delay-only step.
  // A small pause is added between steps to ensure that the device can process the events.
  const executeMacro = useCallback(
    async (steps: MacroSteps) => {
      const macro: KeyboardMacroStep[] = [];

      for (const [_, step] of steps.entries()) {
        const keyValues = (step.keys || []).map(key => keys[key]).filter(Boolean);
        const modifierMask: number = (step.modifiers || [])

          .map(mod => modifiers[mod])

          .reduce((acc, val) => acc + val, 0);

        // If the step has keys and/or modifiers, press them and hold for the delay
        if (keyValues.length > 0 || modifierMask > 0) {
          macro.push({ keys: keyValues, modifier: modifierMask, delay: 20 });
          macro.push({ ...MACRO_RESET_KEYBOARD_STATE, delay: step.delay || 100 });
        }
      }

      if (!rpcHidChannel || rpcHidChannel.readyState !== "open" || !macro.length) return;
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
        for (let i = 0; i < macro.length; i += MACRO_CHUNK_STEPS) {
          if (ac.signal.aborted || channel.readyState !== "open") return;

          const chunk = macro.slice(i, i + MACRO_CHUNK_STEPS);
          const chunkMs = chunk.reduce((sum, step) => sum + step.delay, 0);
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
            }, chunkMs + MACRO_CHUNK_GRACE_MS);
            ac.signal.addEventListener("abort", onAbort);
            channel.addEventListener("close", onChannelClose);
            macroChunk = waiter;
            try {
              sendKeyboardMacroEventHidRpc(chunk);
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
    [
      rpcHidChannel,
      sendKeyboardMacroEventHidRpc,
      cancelOngoingKeyboardMacroHidRpc,
      setPasteModeEnabled,
    ],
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
    cleanup,
    cancelExecuteMacro,
    pauseKeepAlive,
  };
}
