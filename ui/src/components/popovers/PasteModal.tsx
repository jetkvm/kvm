import { ArrowElbowDownLeftIcon } from "@phosphor-icons/react/ArrowElbowDownLeft";
import { EyeIcon } from "@phosphor-icons/react/Eye";
import { EyeSlashIcon } from "@phosphor-icons/react/EyeSlash";
import { KeyboardIcon } from "@phosphor-icons/react/Keyboard";
import { WarningCircleIcon } from "@phosphor-icons/react/WarningCircle";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { cx } from "@/cva.config";
import { missingChars } from "@/keyboardLayouts";
import notifications from "@/notifications";
import { Button } from "@components/Button";
import { Panel } from "@components/Card";
import { InputFieldWithLabel } from "@components/InputField";
import { usePopoverClose } from "@components/Popover";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { TextAreaWithLabel } from "@components/TextArea";
import { useHidStore, useSettingsStore, useUiStore } from "@hooks/stores";
import useGuestClipboard from "@hooks/useGuestClipboard";
import useKeyboard from "@hooks/useKeyboard";
import useKeyboardLayout from "@hooks/useKeyboardLayout";
import { m } from "@localizations/messages.js";

const defaultDelay = 20;

export default function PasteModal() {
  const TextAreaRef = useRef<HTMLTextAreaElement>(null);
  const isPasteInProgress = useHidStore(state => state.isPasteInProgress);
  const [textValue, setTextValue] = useState("");
  const [hideText, setHideText] = useState(false);
  const { pendingPasteText, setPendingPasteText } = useUiStore();

  const { pasteText, cancelExecuteMacro } = useKeyboard();
  const { guestClipboard, pasteViaGuest } = useGuestClipboard();

  const [delayValue, setDelayValue] = useState(defaultDelay);
  const delay = useMemo(() => {
    if (delayValue < 0 || delayValue > 65534) {
      return defaultDelay;
    }
    return delayValue;
  }, [delayValue]);
  const close = usePopoverClose();

  const debugMode = useSettingsStore(state => state.debugMode);
  const delayClassName = useMemo(() => (debugMode ? "" : "hidden"), [debugMode]);

  const selectedKeyboard = useKeyboardLayout();
  const invalidChars = useMemo(
    () => (selectedKeyboard ? missingChars(selectedKeyboard, textValue) : []),
    [selectedKeyboard, textValue],
  );

  const onCancelPasteMode = useCallback(() => {
    void cancelExecuteMacro();
  }, [cancelExecuteMacro]);

  // A clipboard chord on the video with no OS Services clipboard hands its
  // text here, so the layout check is visible before anything is typed.
  useEffect(() => {
    if (pendingPasteText === null) return;
    setTextValue(pendingPasteText);
    setPendingPasteText(null);
  }, [pendingPasteText, setPendingPasteText]);

  const onConfirmPaste = useCallback(async () => {
    const text = textValue;

    try {
      // An OS Services clipboard pastes the text whole; without one it is typed.
      if ((await pasteViaGuest(text)) !== "unavailable") return;
      await pasteText(text, delay);
    } catch (error) {
      console.error("Failed to paste text:", error);
      notifications.error(m.paste_modal_failed_paste({ error: String(error) }));
    }
  }, [pasteText, delay, textValue, pasteViaGuest]);

  useEffect(() => {
    TextAreaRef.current?.focus();
  }, [hideText]);

  return (
    <Panel>
      <div data-stagger className="space-y-4 p-4">
        <SettingsPageHeader title={m.paste_text()} description={m.paste_text_description()} />

        <div
          className="space-y-2"
          onKeyUp={e => e.stopPropagation()}
          onKeyDown={e => e.stopPropagation()}
          onKeyDownCapture={e => e.stopPropagation()}
          onKeyUpCapture={e => e.stopPropagation()}
        >
          <TextAreaWithLabel
            ref={TextAreaRef}
            label={
              <div className="flex items-center justify-between">
                {m.paste_modal_paste_from_host()}
                <div className="-my-1 -mr-2.5">
                  <Button
                    size="XS"
                    theme="blank"
                    LeadingIcon={hideText ? EyeSlashIcon : EyeIcon}
                    text={hideText ? m.paste_modal_show_text() : m.paste_modal_hide_text()}
                    onClick={() => setHideText(!hideText)}
                  />
                </div>
              </div>
            }
            rows={4}
            value={textValue}
            className={hideText ? "[-webkit-text-security:disc]" : undefined}
            onKeyUp={e => e.stopPropagation()}
            onKeyDown={e => {
              e.stopPropagation();
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                void onConfirmPaste();
              } else if (e.key === "Escape") {
                e.preventDefault();
                onCancelPasteMode();
              }
            }}
            onChange={e => {
              setTextValue(e.target.value);
            }}
          />

          {invalidChars.length > 0 && (
            <div className="flex items-start gap-x-1.5 text-xs leading-4 text-danger-ink">
              <WarningCircleIcon weight="fill" className="size-4 shrink-0" />
              <span>
                {hideText
                  ? m.paste_modal_invalid_chars_hidden()
                  : `${m.paste_modal_invalid_chars_intro()} ${invalidChars.join(", ")}`}
              </span>
            </div>
          )}
        </div>

        <div className={cx("space-y-2", delayClassName)}>
          <InputFieldWithLabel
            type="number"
            size="SM"
            label={m.paste_modal_delay_between_keys()}
            placeholder={m.paste_modal_delay_between_keys()}
            min={50}
            max={65534}
            value={delayValue}
            onChange={e => {
              setDelayValue(parseInt(e.target.value, 10));
            }}
          />
          {delayValue < 50 ||
            (delayValue > 65534 && (
              <div className="flex items-start gap-x-1.5 text-xs leading-4 text-danger-ink">
                <WarningCircleIcon weight="fill" className="size-4 shrink-0" />
                <span>{m.paste_modal_delay_out_of_range({ min: 50, max: 65534 })}</span>
              </div>
            ))}
        </div>

        <div className="flex items-center gap-x-2">
          {!guestClipboard?.write && selectedKeyboard && (
            <span
              className="flex min-w-0 items-center gap-x-1.5 text-xs leading-4 text-ink-subtle"
              title={m.paste_modal_sending_using_layout({
                iso: selectedKeyboard.id,
                name: selectedKeyboard.name,
              })}
            >
              <KeyboardIcon className="size-4 shrink-0" />
              <span className="truncate">{selectedKeyboard.name}</span>
            </span>
          )}
          <span className="flex-1" />
          <Button
            size="SM"
            theme="light"
            text={m.cancel()}
            onClick={() => {
              onCancelPasteMode();
              close();
            }}
          />
          <Button
            size="SM"
            theme="primary"
            text={m.paste_modal_confirm_paste()}
            disabled={isPasteInProgress}
            onClick={onConfirmPaste}
            LeadingIcon={ArrowElbowDownLeftIcon}
          />
        </div>
      </div>
    </Panel>
  );
}
