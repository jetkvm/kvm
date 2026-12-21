import { useCallback, useRef } from "react";

import {
  KeyboardLedStateMessage,
  KeyboardMacroStateMessage,
  KeyboardMacroStep,
  KeysDownStateMessage,
  type RpcMessage,
  TYPE_TEXT_FIRST,
  TYPE_TEXT_LAST,
  TYPE_TEXT_PASTE,
} from "@/hooks/hidRpc";
import { hidKeyBufferSize, useHidStore, useRTCStore } from "@/hooks/stores";
import { useHidRpc } from "@/hooks/useHidRpc";
import { keys, modifiers } from "@/keyboardMappings";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

const MACRO_RESET_KEYBOARD_STATE = {
  keys: new Array(hidKeyBufferSize).fill(0),
  modifier: 0,
  delay: 0,
};

const TEXT_CHUNK_CHARS = 512;
const MAX_PASTE_BYTES = 1 << 20;
const KEY_PRESS_MS = 20;
const TYPE_DELAY_MS = 20;

let lastRun = 0;
let activeRun = 0;
const runs = new Map<number, (ran: boolean) => void>();
const startedRuns = new Set<number>();
const pasteRuns = new Set<number>();

export interface MacroStep {
  keys: string[] | null;
  modifiers: string[] | null;
  delay: number;
}

export type MacroSteps = MacroStep[];

// The device page receives keyboard replies once per channel. The toolbar,
// video and virtual keyboard can all send input on that same channel.
export function handleKeyboardMessage(message: RpcMessage) {
  const hid = useHidStore.getState();
  if (message instanceof KeysDownStateMessage) {
    hid.setKeysDownState(message.keysDownState);
  } else if (message instanceof KeyboardLedStateMessage) {
    hid.setKeyboardLedState(message.keyboardLedState);
  } else if (message instanceof KeyboardMacroStateMessage) {
    const { state, run } = message;
    if (state) {
      activeRun = run;
      startedRuns.add(run);
      hid.setPasteModeEnabled(pasteRuns.has(run));
    } else {
      if (run === activeRun) hid.setPasteModeEnabled(false);
      runs.get(run)?.(startedRuns.delete(run));
    }
  }
}

export default function useKeyboard() {
  const rpcHidChannel = useRTCStore(state => state.rpcHidChannel);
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
  } = useHidRpc();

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

  const releaseHeldKey = useCallback(
    (key: number) => {
      if (heldKeysRef.current.has(key)) sendKeypress(key, false);
    },
    [sendKeypress],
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
    (send: (run: number) => boolean) => {
      const channel = rpcHidChannel;
      if (!channel || channel.readyState !== "open") return Promise.resolve(false);
      lastRun = (lastRun % 255) + 1;
      const run = lastRun;
      return new Promise<boolean>(resolve => {
        const finish = (finished: boolean) => {
          channel.removeEventListener("close", closed);
          runs.delete(run);
          pasteRuns.delete(run);
          resolve(finished);
        };
        const closed = () => {
          if (run === activeRun) setPasteModeEnabled(false);
          finish(false);
        };
        startedRuns.delete(run);
        pasteRuns.delete(run);
        const replaces = runs.size > 0;
        runs.set(run, finish);
        channel.addEventListener("close", closed);
        if (replaces) cancelOngoingKeyboardMacroHidRpc();
        if (!send(run)) finish(false);
      });
    },
    [rpcHidChannel, setPasteModeEnabled, cancelOngoingKeyboardMacroHidRpc],
  );

  const executeMacro = useCallback(
    async (steps: MacroSteps) => {
      if (steps.some(step => (step.keys?.length ?? 0) > hidKeyBufferSize)) {
        notifications.error(m.macro_step_too_many_keys({ max: hidKeyBufferSize }));
        return false;
      }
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
      return runOnDevice(run => sendKeyboardMacroEventHidRpc(run, macro));
    },
    [runOnDevice, sendKeyboardMacroEventHidRpc],
  );

  const pasteText = useCallback(
    async (text: string, delay: number) => {
      const pieces: string[] = [];
      let piece = "";
      const normalized = text.replace(/\r\n?/g, "\n").normalize("NFC");
      if (new TextEncoder().encode(normalized).length > MAX_PASTE_BYTES) {
        throw new Error("The text is larger than the 1 MiB paste limit");
      }
      for (const { segment } of new Intl.Segmenter().segment(normalized)) {
        if (piece && Array.from(piece).length + Array.from(segment).length > TEXT_CHUNK_CHARS) {
          pieces.push(piece);
          piece = "";
        }
        piece += segment;
      }
      if (piece) pieces.push(piece);
      if (!pieces.length) return;
      const sent = await runOnDevice(run => {
        pasteRuns.add(run);
        return pieces.every((piece, i) => {
          let flags = TYPE_TEXT_PASTE;
          if (i === 0) flags |= TYPE_TEXT_FIRST;
          if (i === pieces.length - 1) flags |= TYPE_TEXT_LAST;
          return sendTypeTextHidRpc(piece, delay, flags, run);
        });
      });
      if (!sent) throw new Error("The paste did not finish on the device");
    },
    [runOnDevice, sendTypeTextHidRpc],
  );

  const typeText = useCallback(
    async (text: string) => {
      if (Array.from(text).length > TEXT_CHUNK_CHARS) return pasteText(text, TYPE_DELAY_MS);
      if (!rpcHidReady || !sendTypeTextHidRpc(text, TYPE_DELAY_MS)) {
        throw new Error("The text did not reach the device");
      }
    },
    [pasteText, rpcHidReady, sendTypeTextHidRpc],
  );

  const cancelExecuteMacro = useCallback(async () => {
    cancelOngoingKeyboardMacroHidRpc();
  }, [cancelOngoingKeyboardMacroHidRpc]);

  return {
    handleKeyPress,
    resetKeyboardState,
    releaseHeldKey,
    releaseHeldKeys,
    executeMacro,
    pasteText,
    typeText,
    cleanup,
    cancelExecuteMacro,
    pauseKeepAlive,
  };
}
