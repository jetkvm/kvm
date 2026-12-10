// Helpers for pasting into the target. Free of React and of the device
// connection, so the unit checks load them on their own.

type KeyLike = Pick<KeyboardEvent, "key" | "code" | "ctrlKey" | "shiftKey" | "altKey" | "metaKey">;

// A physical key always carries a code. A key event without one was injected
// by software with a virtual key only, which is how dictation tools press
// Ctrl+V after putting the text on the clipboard.
function isInjectedKey(e: KeyLike) {
  return e.code === "" || e.code === "Unidentified";
}

function isVKey(e: KeyLike) {
  return e.code === "KeyV" || (isInjectedKey(e) && e.key.toLowerCase() === "v");
}

// On a device with OS Services, Ctrl+Shift+V and Ctrl+Shift+C (Cmd on macOS)
// move the clipboard between this browser and the target instead of reaching
// the target as keystrokes.
function isClipboardChord(e: KeyLike) {
  return (
    (e.ctrlKey || e.metaKey) && e.shiftKey && !e.altKey && (e.code === "KeyV" || e.code === "KeyC")
  );
}

// Ctrl+V and Ctrl+Shift+V (Cmd on a Mac) each paste the client clipboard
// when their switch is on; otherwise the combination reaches the target.
export function isClientPasteShortcut(e: KeyLike, ctrlV: boolean, ctrlShiftV: boolean) {
  if (!isVKey(e) || !(e.ctrlKey || e.metaKey) || e.altKey) return false;
  return e.shiftKey ? ctrlShiftV : ctrlV;
}

// A plain Ctrl+V injected without a key code, which is how dictation tools
// paste. A person's plain Ctrl+V has a key code and follows its switch.
export function isInjectedPasteChord(e: KeyLike) {
  return isInjectedKey(e) && isVKey(e) && e.ctrlKey && !e.shiftKey && !e.altKey && !e.metaKey;
}

// Simulated typing (Windows VK_PACKET, some soft keyboards) carries no key
// code, only the character.
export function isTypedCharacter(e: KeyLike) {
  if (!isInjectedKey(e) || e.ctrlKey || e.metaKey || e.altKey) return false;
  if (e.key === "Enter") return true;
  // One code point: a BMP character or a surrogate pair. Named keys such as
  // "Process" or "Dead" are longer.
  const first = e.key.charCodeAt(0);
  return e.key.length === 1 || (e.key.length === 2 && first >= 0xd800 && first <= 0xdbff);
}

export interface ClipboardKeySettings {
  osServices: boolean;
  pasteOnCtrlV: boolean;
  pasteOnCtrlShiftV: boolean;
}

// What a key on the video does with the clipboard instead of reaching the
// target as keys:
// - "copy": Ctrl+Shift+C on a device with OS Services copies the target's
//   selection into this browser's clipboard.
// - "paste": the chord of a paste switch pastes this browser's clipboard: an
//   OS Services clipboard takes it whole, and without one it is typed.
// - "popover": Ctrl+Shift+V on a device with OS Services while its paste
//   switch is off pastes the same way, but without an OS Services clipboard
//   it opens the paste popover instead of typing.
// - "injected": a dictation tool's Ctrl+V, whatever the Ctrl+V switch says.
//   The browser's paste puts the text into the hidden text input, which types
//   it into the target.
export type ClipboardChord = "copy" | "paste" | "popover" | "injected";

export function clipboardChord(
  e: KeyLike,
  { osServices, pasteOnCtrlV, pasteOnCtrlShiftV }: ClipboardKeySettings,
): ClipboardChord | null {
  if (osServices && isClipboardChord(e) && e.code === "KeyC") return "copy";
  if (isInjectedPasteChord(e)) return "injected";
  if (isClientPasteShortcut(e, pasteOnCtrlV, pasteOnCtrlShiftV)) return "paste";
  if (osServices && isClipboardChord(e)) return "popover";
  return null;
}

// What a text field gained since it was last read: the text added at its
// end, or the whole value when a tool replaced it.
export function insertedText(previous: string, value: string) {
  return value.startsWith(previous) ? value.slice(previous.length) : value;
}

// Collects text that arrives in pieces and hands it on as one once no piece
// has come for waitMs.
export function collectText(flush: (text: string) => void, waitMs = 30) {
  let text = "";
  let timer: ReturnType<typeof setTimeout> | undefined;
  return (piece: string) => {
    text += piece;
    clearTimeout(timer);
    timer = setTimeout(() => {
      const collected = text;
      text = "";
      flush(collected);
    }, waitMs);
  };
}

export interface PasteQueue {
  // Runs the paste once the ones queued before it have finished. Resolves
  // true when it ran, false when a cancel dropped it before or while it ran.
  run(paste: () => Promise<void>): Promise<boolean>;
  // Drops every paste not yet finished; stopping the one the device is
  // typing is up to the caller.
  cancel(): void;
}

// A new paste on the device replaces one that is still typing, which cut off
// text that arrived in pieces, so each paste waits for the one before it.
export function createPasteQueue(): PasteQueue {
  let tail: Promise<unknown> = Promise.resolve();
  let generation = 0;
  return {
    run(paste) {
      const queued = generation;
      const result = tail.then(async () => {
        if (queued !== generation) return false;
        try {
          await paste();
          // The device also reports a paste it stopped on a cancel as ended.
          return queued === generation;
        } catch (error) {
          // A paste stopped by a cancel did not fail.
          if (queued !== generation) return false;
          throw error;
        }
      });
      tail = result.catch(() => undefined);
      return result;
    },
    cancel() {
      generation++;
      // A paste whose end never comes back must not hold up the next one.
      tail = Promise.resolve();
    },
  };
}
