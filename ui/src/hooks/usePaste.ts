import { useCallback } from "react";

import useKeyboard from "@/hooks/useKeyboard";
import { createPasteQueue } from "@/keyboardPaste";

// The paste popover's default delay between keys.
export const pasteKeyDelayMs = 20;

const pastes = createPasteQueue();

// Text pasted into the target, from the paste popover, the clipboard
// shortcuts or dictation tools, is typed by the device (useKeyboard's
// pasteText) one paste after another. cancelPaste stops the one being typed
// and drops the ones waiting behind it.
export default function usePaste() {
  const { pasteText: typeOnDevice, cancelExecuteMacro } = useKeyboard();

  const pasteText = useCallback(
    (text: string, delay = pasteKeyDelayMs) => pastes.run(() => typeOnDevice(text, delay)),
    [typeOnDevice],
  );

  const cancelPaste = useCallback(async () => {
    pastes.cancel();
    await cancelExecuteMacro();
  }, [cancelExecuteMacro]);

  return { pasteText, cancelPaste };
}
