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
  const textKeys = useRef(new Set<string>());
  const byPosition = useRef(new Map<string, number>());

  const modifierGroups = useMemo(
    () => [
      { members: [keys.ShiftLeft, keys.ShiftRight], on: (e: KeyboardEvent) => e.shiftKey },
      ...(macClient
        ? [{ members: [keys.AltLeft, keys.AltRight], on: (e: KeyboardEvent) => e.altKey }]
        : []),
    ],
    [macClient],
  );

  const syncHeld = useCallback(
    (e: KeyboardEvent, own: number | undefined) => {
      for (const { members, on } of modifierGroups) {
        if (on(e)) {
          const tracked = members.some(hidKey => hidKey === own || held.current.has(hidKey));
          if (!tracked) held.current.set(members[0], false);
          continue;
        }
        for (const hidKey of members) {
          if (hidKey === own) continue;
          if (held.current.get(hidKey)) handleKeyPress(hidKey, false);
          held.current.delete(hidKey);
        }
      }
    },
    [handleKeyPress, modifierGroups],
  );

  const hidKey = useCallback(
    (e: KeyboardEvent, code: string, down: boolean) => {
      if (enabled) syncHeld(e, keys[code]);
      const sent = byPosition.current.get(code);
      byPosition.current.delete(code);
      if (!down) return sent ?? keys[code];
      const text = enabled && makesText(e, macClient);
      const key = (enabled && !text ? shortcutKey(e, code, layout) : undefined) ?? keys[code];
      if (sent !== undefined && (text || sent !== key)) handleKeyPress(sent, false);
      if (enabled && !text && key !== undefined) byPosition.current.set(code, key);
      return key;
    },
    [enabled, handleKeyPress, layout, macClient, syncHeld],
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
    const text = take();
    if (!text) return;
    releaseHeld();
    void sendText(text);
  }, [releaseHeld, sendText, take]);

  const keyDown = useCallback(
    (e: KeyboardEvent) => {
      if (!enabled) return false;
      if (!makesText(e, macClient)) {
        textKeys.current.delete(e.code);
        return false;
      }
      if (field && document.activeElement !== field) {
        if (e.repeat && macClient) {
          e.preventDefault();
          return true;
        }
        field.focus({ preventScroll: true });
        field.setSelectionRange(field.value.length, field.value.length);
      }
      textKeys.current.add(e.code);
      if (e.defaultPrevented && !e.isComposing && Array.from(e.key).length === 1) {
        releaseHeld();
        void sendText(e.key);
      }
      return true;
    },
    [enabled, field, macClient, releaseHeld, sendText],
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
      if (textKeys.current.delete(e.code)) return true;
      if (hidKey === keys.CapsLock) return true;
      if (hidKey === undefined || !held.current.has(hidKey)) return false;
      const down = held.current.get(hidKey);
      held.current.delete(hidKey);
      return !down;
    },
    [enabled],
  );

  useEffect(() => {
    const forget = () => {
      held.current.clear();
      textKeys.current.clear();
      byPosition.current.clear();
    };
    window.addEventListener("blur", forget);
    document.addEventListener("visibilitychange", forget);
    return () => {
      window.removeEventListener("blur", forget);
      document.removeEventListener("visibilitychange", forget);
    };
  }, []);

  useEffect(() => {
    if (!enabled) return;
    const sent = textKeys.current;
    const modifiers = held.current;
    return () => {
      for (const [hidKey, down] of modifiers) if (down) handleKeyPress(hidKey, false);
      sent.clear();
      modifiers.clear();
    };
  }, [enabled, handleKeyPress]);

  useEffect(() => () => compositionEnd(), [compositionEnd, field]);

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
