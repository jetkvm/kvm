import { ArrowDownIcon } from "@phosphor-icons/react/ArrowDown";
import { ArrowUpIcon } from "@phosphor-icons/react/ArrowUp";
import { TrashIcon } from "@phosphor-icons/react/Trash";
import { XIcon } from "@phosphor-icons/react/X";
import { useMemo } from "react";

import { DEFAULT_DELAY } from "@/constants/macros";
import { cx } from "@/cva.config";
import { hidKeyBufferSize } from "@/hooks/stores";
import { KeyboardLayout, keyLabel } from "@/keyboardLayouts";
import { keys, modifiers } from "@/keyboardMappings";
import { Button } from "@components/Button";
import { Combobox, ComboboxOption } from "@components/Combobox";
import FieldLabel from "@components/FieldLabel";
import { Select } from "@components/Select";
import { m } from "@localizations/messages.js";

// Filter out modifier keys since they're handled in the modifiers section
const modifierKeyPrefixes = ["Alt", "Control", "Shift", "Meta"];

const directionLabels: Record<string, () => string> = {
  Left: () => m.macro_modifier_left(),
  Right: () => m.macro_modifier_right(),
};

const modifierOptions = Object.keys(modifiers).map(modifier => {
  const match = modifier.match(/^(Control|Alt|Shift|Meta)(Left|Right)$/);
  const label = match ? `${match[1]} ${directionLabels[match[2]]()}` : modifier;
  return { value: modifier, label };
});

const groupedModifiers: Record<string, typeof modifierOptions> = {
  Control: modifierOptions.filter(mod => mod.value.startsWith("Control")),
  Shift: modifierOptions.filter(mod => mod.value.startsWith("Shift")),
  Alt: modifierOptions.filter(mod => mod.value.startsWith("Alt")),
  Meta: modifierOptions.filter(mod => mod.value.startsWith("Meta")),
};

// not going to localize these since they're short time intervals
const basePresetDelays = [
  { value: "50", label: "50ms" },
  { value: "100", label: "100ms" },
  { value: "200", label: "200ms" },
  { value: "300", label: "300ms" },
  { value: "500", label: "500ms" },
  { value: "750", label: "750ms" },
  { value: "1000", label: "1000ms" },
  { value: "1500", label: "1500ms" },
  { value: "2000", label: "2000ms" },
];

const PRESET_DELAYS = basePresetDelays.map(delay => {
  if (Number.parseInt(delay.value, 10) === DEFAULT_DELAY) {
    return { ...delay, label: "Default" };
  }
  return delay;
});

interface MacroStep {
  keys: string[];
  modifiers: string[];
  delay: number;
}

interface MacroStepCardProps {
  step: MacroStep;
  stepIndex: number;
  onDelete?: () => void;
  onMoveUp?: () => void;
  onMoveDown?: () => void;
  onKeySelect: (option: { value: string | null; keys?: string[] }) => void;
  onKeyQueryChange: (query: string) => void;
  keyQuery: string;
  onModifierChange: (modifiers: string[]) => void;
  onDelayChange: (delay: number) => void;
  isLastStep: boolean;
  keyboard: KeyboardLayout | null;
}

const ensureArray = <T,>(arr: T[] | null | undefined): T[] => {
  return Array.isArray(arr) ? arr : [];
};

export function MacroStepCard({
  step,
  stepIndex,
  onDelete,
  onMoveUp,
  onMoveDown,
  onKeySelect,
  onKeyQueryChange,
  keyQuery,
  onModifierChange,
  onDelayChange,
  isLastStep,
  keyboard,
}: Readonly<MacroStepCardProps>) {
  const keyOptions = useMemo(
    () =>
      Object.keys(keys)
        .filter(key => !modifierKeyPrefixes.some(prefix => key.startsWith(prefix)))
        .map(key => ({
          value: key,
          label: keyLabel(keyboard, key),
        })),
    [keyboard],
  );

  const handleModifierToggle = (optionValue: string) => {
    const modifiersArray = ensureArray(step.modifiers);
    const isSelected = modifiersArray.includes(optionValue);
    const newModifiers = isSelected
      ? modifiersArray.filter(m => m !== optionValue)
      : [...modifiersArray, optionValue];
    onModifierChange(newModifiers);
  };

  const filteredKeys = useMemo(() => {
    const selectedKeys = ensureArray(step.keys);
    const availableKeys = keyOptions.filter(option => !selectedKeys.includes(option.value));

    if (keyQuery === "") {
      return availableKeys;
    } else {
      return availableKeys.filter(option =>
        option.label.toLowerCase().includes(keyQuery.toLowerCase()),
      );
    }
  }, [keyOptions, keyQuery, step.keys]);

  return (
    <div>
      <div className="mb-2 flex items-center justify-between">
        <div className="flex items-center gap-1.5">
          <span className="flex size-6 items-center justify-center rounded-full bg-accent/10 text-xs font-semibold text-accent-ink">
            {stepIndex + 1}
          </span>
        </div>

        <div className="flex items-center space-x-2">
          <div className="flex items-center gap-1">
            <Button
              size="XS"
              theme="light"
              onClick={onMoveUp}
              disabled={stepIndex === 0}
              LeadingIcon={ArrowUpIcon}
            />
            <Button
              size="XS"
              theme="light"
              onClick={onMoveDown}
              disabled={isLastStep}
              LeadingIcon={ArrowDownIcon}
            />
          </div>
          {onDelete && (
            <Button
              size="XS"
              theme="light"
              className="text-danger-ink"
              text={m.delete()}
              LeadingIcon={TrashIcon}
              onClick={onDelete}
            />
          )}
        </div>
      </div>

      <div className="mt-2 space-y-4">
        <div className="flex w-full flex-col gap-2">
          <FieldLabel
            label={m.macro_step_modifiers_label()}
            description={m.macro_step_modifiers_description()}
          />
          <div className="inline-flex flex-wrap gap-3">
            {Object.entries(groupedModifiers).map(([group, mods]) => (
              <div
                key={group}
                className="relative min-w-[120px] rounded-lg border border-line-strong p-2"
              >
                <span className="absolute -top-2.5 left-2 bg-surface px-1 text-xs font-medium text-ink-subtle">
                  {group}
                </span>
                <div className="flex flex-wrap gap-4 pt-1">
                  {mods.map(option => (
                    <Button
                      key={option.value}
                      size="XS"
                      theme={
                        ensureArray(step.modifiers).includes(option.value) ? "primary" : "light"
                      }
                      text={option.label.split(" ")[1] || option.label}
                      onClick={() => handleModifierToggle(option.value)}
                    />
                  ))}
                </div>
              </div>
            ))}
          </div>
        </div>

        <div className="flex w-full flex-col gap-1">
          <div className="flex items-center gap-1">
            <FieldLabel
              label={m.macro_step_keys_label()}
              description={
                <span
                  className={cx(
                    ensureArray(step.keys).length > hidKeyBufferSize && "text-danger-ink",
                  )}
                >
                  {m.macro_step_keys_description({ max: hidKeyBufferSize })}
                </span>
              }
            />
          </div>

          {step.keys?.length > 0 && (
            <div className="flex flex-wrap gap-1 pb-2">
              {step.keys.map((key, keyIndex) => (
                <span
                  key={`key-${keyIndex}`}
                  className="inline-flex items-center rounded-md bg-accent/10 px-1 py-0.5 text-xs font-medium text-accent-ink"
                >
                  <span className="px-1">{keyLabel(keyboard, key)}</span>
                  <Button
                    size="XS"
                    theme="blank"
                    onClick={() => {
                      const newKeys = step.keys.filter((_, i) => i !== keyIndex);
                      onKeySelect({ value: null, keys: newKeys });
                    }}
                    LeadingIcon={XIcon}
                  />
                </span>
              ))}
            </div>
          )}
          <div className="relative w-full">
            <Combobox
              onChange={option => {
                const selectedOption = option as ComboboxOption | null;
                onKeySelect({ value: selectedOption?.value ?? null });
                onKeyQueryChange("");
              }}
              displayValue={() => keyQuery}
              onInputChange={onKeyQueryChange}
              options={() => filteredKeys}
              disabledMessage={m.macro_step_max_keys_reached()}
              size="SM"
              immediate
              disabled={ensureArray(step.keys).length >= hidKeyBufferSize}
              placeholder={
                ensureArray(step.keys).length >= hidKeyBufferSize
                  ? m.macro_step_max_keys_reached()
                  : m.macro_step_search_for_key()
              }
              emptyMessage={m.macro_step_no_matching_keys_found()}
            />
          </div>
        </div>

        <div className="flex w-full flex-col gap-1">
          <div className="flex items-center gap-1">
            <FieldLabel
              label={m.macro_step_duration_label()}
              description={m.macro_step_duration_description()}
            />
          </div>
          <div className="flex items-center gap-3">
            <Select
              size="SM"
              fullWidth
              value={step.delay.toString()}
              onChange={next => onDelayChange(Number.parseInt(next, 10))}
              options={PRESET_DELAYS}
            />
          </div>
        </div>
      </div>
    </div>
  );
}
