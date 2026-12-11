import { useCallback, useEffect, useMemo, useRef } from "react";

import type { KeyboardLayout } from "@/keyboardLayouts";
import { keys } from "@/keyboardMappings";
import useTextCapture from "@hooks/useTextCapture";

interface Options {
  field: HTMLTextAreaElement | null;
  macClient: boolean;
  layout: KeyboardLayout | null;
  typeText: (text: string) => Promise<void>;
  handleKeyPress: (key: number, press: boolean) => void;
}

export function makesText(e: KeyboardEvent, macClient: boolean) {
  if (e.isComposing || e.key === "Dead" || e.key === "Process") return true;
  if (Array.from(e.key).length !== 1 || e.metaKey) return false;
  const altGr = e.getModifierState("AltGraph");
  if (e.ctrlKey && !altGr) return false;
  return !e.altKey || altGr || macClient;
}

export function shortcutKey(e: KeyboardEvent, code: string, layout: KeyboardLayout | null) {
  if (!layout || !(code in layout.keys) || Array.from(e.key).length !== 1) return undefined;
  const char = e.key.toLowerCase();
  if (e.shiftKey && char === e.key.toUpperCase()) return undefined;
  const strokes = layout.chars[char];
  if (strokes?.length !== 1 || strokes[0].modifiers?.length) return undefined;
  return keys[strokes[0].key];
}

export default function useTypeByCharacter({
  field,
  macClient,
  layout,
  typeText,
  handleKeyPress,
}: Options) {
  const enabled = field !== null;
  const input = useRef<HTMLTextAreaElement | null>(null);
  const capture = useTextCapture(input, layout, typeText, false);
  const { take, sendText, reset, compositionStart, compositionEnd, skipped } = capture;
  const held = useRef(new Map<number, boolean>());
  const textKeys = useRef(new Map<string, number | null>());
  const waiting = useRef<{ code: string; hidKey: number } | null>(null);
  const byPosition = useRef(new Map<string, number>());

  const hidKey = useCallback(
    (e: KeyboardEvent, code: string, down: boolean) => {
      const sent = byPosition.current.get(code);
      byPosition.current.delete(code);
      if (!down) return sent ?? keys[code];
      const text = enabled && makesText(e, macClient);
      const key = (enabled && !text ? shortcutKey(e, code, layout) : undefined) ?? keys[code];
      if (sent !== undefined && (text || sent !== key)) handleKeyPress(sent, false);
      if (enabled && !text && key !== undefined) byPosition.current.set(code, key);
      return key;
    },
    [enabled, handleKeyPress, layout, macClient],
  );

  const deferred = useCallback(
    (hidKey: number) =>
      hidKey === keys.ShiftLeft ||
      hidKey === keys.ShiftRight ||
      hidKey === keys.AltRight ||
      (macClient && hidKey === keys.AltLeft),
    [macClient],
  );

  const pressHeld = useCallback(() => {
    for (const [hidKey, down] of held.current) {
      if (down) continue;
      handleKeyPress(hidKey, true);
      held.current.set(hidKey, true);
    }
  }, [handleKeyPress]);

  const releaseHeld = useCallback(() => {
    for (const [hidKey, down] of held.current) {
      if (!down) continue;
      handleKeyPress(hidKey, false);
      held.current.set(hidKey, false);
    }
  }, [handleKeyPress]);

  const onInput = useCallback(() => {
    waiting.current = null;
    const text = take();
    if (!text) return;
    releaseHeld();
    void sendText(text);
  }, [releaseHeld, sendText, take]);

  const keyDown = useCallback(
    (e: KeyboardEvent, hidKey: number | undefined) => {
      if (!enabled) return false;
      if (!makesText(e, macClient)) {
        textKeys.current.delete(e.code);
        return false;
      }
      if (field && document.activeElement !== field) {
        field.focus({ preventScroll: true });
        field.setSelectionRange(field.value.length, field.value.length);
      }
      if (e.repeat && textKeys.current.get(e.code)) {
        e.preventDefault();
        return true;
      }
      textKeys.current.set(e.code, null);
      if (hidKey === undefined || e.key === "Dead" || e.key === "Process" || e.isComposing) {
        return true;
      }
      const pending = { code: e.code, hidKey };
      waiting.current = pending;
      setTimeout(() => {
        if (waiting.current !== pending) return;
        waiting.current = null;
        if (!textKeys.current.has(pending.code)) return;
        pressHeld();
        handleKeyPress(pending.hidKey, true);
        textKeys.current.set(pending.code, pending.hidKey);
      }, 0);
      return true;
    },
    [enabled, field, handleKeyPress, macClient, pressHeld],
  );

  const beforePress = useCallback(
    (hidKey: number) => {
      if (!enabled) return false;
      if (hidKey === keys.CapsLock) return true;
      if (deferred(hidKey)) {
        if (!held.current.has(hidKey)) held.current.set(hidKey, false);
        return true;
      }
      pressHeld();
      return false;
    },
    [deferred, enabled, pressHeld],
  );

  const keyUp = useCallback(
    (e: KeyboardEvent, hidKey: number | undefined) => {
      if (!enabled) return false;
      if (textKeys.current.has(e.code)) {
        const pressed = textKeys.current.get(e.code);
        textKeys.current.delete(e.code);
        if (pressed) handleKeyPress(pressed, false);
        return true;
      }
      if (hidKey === keys.CapsLock) return true;
      if (hidKey === undefined || !held.current.has(hidKey)) return false;
      const down = held.current.get(hidKey);
      held.current.delete(hidKey);
      return !down;
    },
    [enabled, handleKeyPress],
  );

  useEffect(() => {
    const forget = () => {
      held.current.clear();
      textKeys.current.clear();
      byPosition.current.clear();
      waiting.current = null;
    };
    window.addEventListener("blur", forget);
    document.addEventListener("visibilitychange", forget);
    return () => {
      window.removeEventListener("blur", forget);
      document.removeEventListener("visibilitychange", forget);
    };
  }, []);

  useEffect(() => {
    if (!field) return;
    const sent = textKeys.current;
    const modifiers = held.current;
    return () => {
      waiting.current = null;
      for (const hidKey of sent.values()) if (hidKey) handleKeyPress(hidKey, false);
      for (const [hidKey, down] of modifiers) if (down) handleKeyPress(hidKey, false);
      sent.clear();
      modifiers.clear();
      compositionEnd();
    };
  }, [compositionEnd, field, handleKeyPress]);

  useEffect(() => {
    input.current = field;
    if (!field) return;
    reset();
    const end = () => {
      compositionEnd();
      onInput();
    };
    field.addEventListener("input", onInput);
    field.addEventListener("compositionstart", compositionStart);
    field.addEventListener("compositionend", end);
    return () => {
      field.removeEventListener("input", onInput);
      field.removeEventListener("compositionstart", compositionStart);
      field.removeEventListener("compositionend", end);
    };
  }, [compositionEnd, compositionStart, field, onInput, reset]);

  return useMemo(
    () => ({ skipped, hidKey, keyDown, beforePress, keyUp }),
    [beforePress, hidKey, keyDown, keyUp, skipped],
  );
}
