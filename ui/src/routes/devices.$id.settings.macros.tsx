import { ArrowDownIcon } from "@phosphor-icons/react/ArrowDown";
import { ArrowElbowDownRightIcon } from "@phosphor-icons/react/ArrowElbowDownRight";
import { ArrowRightIcon } from "@phosphor-icons/react/ArrowRight";
import { ArrowUpIcon } from "@phosphor-icons/react/ArrowUp";
import { CopyIcon } from "@phosphor-icons/react/Copy";
import { PencilSimpleLineIcon } from "@phosphor-icons/react/PencilSimpleLine";
import { PlusIcon } from "@phosphor-icons/react/Plus";
import { TrashIcon } from "@phosphor-icons/react/Trash";
import { useEffect, Fragment, useMemo, useState, useCallback } from "react";
import { useNavigate } from "react-router";

import { MAX_TOTAL_MACROS, COPY_SUFFIX, DEFAULT_DELAY, MACRO_PRESETS } from "@/constants/macros";
import { keyLabel, modifierLabels } from "@/keyboardLayouts";
import notifications from "@/notifications";
import { normalizeSortOrders } from "@/utils";
import { Button } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { LinkCard, LinkCards } from "@components/LinkCard";
import { MacroArt } from "@components/LinkCardArt";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { KeySequence, useMacrosStore, generateMacroId } from "@hooks/stores";
import useKeyboardLayout from "@hooks/useKeyboardLayout";
import { m } from "@localizations/messages.js";

export default function SettingsMacrosRoute() {
  const { macros, loading, initialized, loadMacros, saveMacros } = useMacrosStore();
  const navigate = useNavigate();
  const [actionLoadingId, setActionLoadingId] = useState<string | null>(null);
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false);
  const [macroToDelete, setMacroToDelete] = useState<KeySequence | null>(null);
  const selectedKeyboard = useKeyboardLayout();

  const isMaxMacrosReached = useMemo(() => macros.length >= MAX_TOTAL_MACROS, [macros.length]);

  useEffect(() => {
    if (!initialized) {
      loadMacros();
    }
  }, [initialized, loadMacros]);

  const handleDuplicateMacro = useCallback(
    async (macro: KeySequence) => {
      if (!macro?.id || !macro?.name) {
        notifications.error(m.macros_invalid_data());
        return;
      }

      if (isMaxMacrosReached) {
        notifications.error(m.macros_maximum_macros_reached({ maximum: MAX_TOTAL_MACROS }));
        return;
      }

      setActionLoadingId(macro.id);

      const newMacroCopy: KeySequence = {
        ...structuredClone(macro),
        id: generateMacroId(),
        name: `${macro.name} ${COPY_SUFFIX}`,
        sortOrder: macros.length + 1,
      };

      try {
        await saveMacros(normalizeSortOrders([...macros, newMacroCopy]));
        notifications.success(m.macros_duplicated_success({ name: newMacroCopy.name }));
      } catch (error: unknown) {
        if (error instanceof Error) {
          notifications.error(
            m.macros_failed_duplicate_error({ error: error.message || m.unknown_error() }),
          );
        } else {
          notifications.error(m.macros_failed_duplicate());
        }
      } finally {
        setActionLoadingId(null);
      }
    },
    [isMaxMacrosReached, macros, saveMacros, setActionLoadingId],
  );

  const presets = useMemo(
    () =>
      MACRO_PRESETS.filter(
        preset =>
          !macros.some(
            ({ steps }) =>
              steps.length === 1 &&
              (steps[0].keys ?? []).join() === preset.keys.join() &&
              [...(steps[0].modifiers ?? [])].sort().join() === [...preset.modifiers].sort().join(),
          ),
      ),
    [macros],
  );

  const handleAddPreset = useCallback(
    async (preset: (typeof MACRO_PRESETS)[number]) => {
      setActionLoadingId(preset.name);
      const macro: KeySequence = {
        id: generateMacroId(),
        name: preset.name,
        steps: [{ keys: preset.keys, modifiers: preset.modifiers, delay: DEFAULT_DELAY }],
        sortOrder: macros.length + 1,
      };

      try {
        await saveMacros(normalizeSortOrders([...macros, macro]));
        notifications.success(m.macros_created_success({ name: macro.name }));
      } catch (error: unknown) {
        if (error instanceof Error) {
          notifications.error(
            m.macros_failed_create_error({ error: error.message || m.unknown_error() }),
          );
        } else {
          notifications.error(m.macros_failed_create());
        }
      } finally {
        setActionLoadingId(null);
      }
    },
    [macros, saveMacros],
  );

  const handleMoveMacro = useCallback(
    async (index: number, direction: "up" | "down", macroId: string) => {
      if (!Array.isArray(macros) || macros.length === 0) {
        notifications.error(m.macros_no_macros_available());
        return;
      }

      const newIndex = direction === "up" ? index - 1 : index + 1;
      if (newIndex < 0 || newIndex >= macros.length) return;

      setActionLoadingId(macroId);

      try {
        const newMacros = [...macros];
        [newMacros[index], newMacros[newIndex]] = [newMacros[newIndex], newMacros[index]];
        const updatedMacros = normalizeSortOrders(newMacros);

        await saveMacros(updatedMacros);
        notifications.success(m.macros_order_updated());
      } catch (error: unknown) {
        if (error instanceof Error) {
          notifications.error(
            m.macros_failed_reorder_error({ error: error.message || m.unknown_error() }),
          );
        } else {
          notifications.error(m.macros_failed_reorder());
        }
      } finally {
        setActionLoadingId(null);
      }
    },
    [macros, saveMacros, setActionLoadingId],
  );

  const handleDeleteMacro = useCallback(async () => {
    if (!macroToDelete?.id) return;

    setActionLoadingId(macroToDelete.id);
    try {
      const updatedMacros = normalizeSortOrders(macros.filter(m => m.id !== macroToDelete.id));
      await saveMacros(updatedMacros);
      notifications.success(m.macros_deleted_success({ name: macroToDelete.name }));
      setShowDeleteConfirm(false);
      setMacroToDelete(null);
    } catch (error: unknown) {
      if (error instanceof Error) {
        notifications.error(
          m.macros_failed_delete_error({ error: error.message || m.unknown_error() }),
        );
      } else {
        notifications.error(m.macros_failed_delete());
      }
    } finally {
      setActionLoadingId(null);
    }
  }, [macroToDelete, macros, saveMacros]);

  const MacroList = useMemo(
    () => (
      <>
        <SettingsSection>
          {macros.map((macro, index) => (
            <div key={macro.id} className="flex flex-wrap items-center gap-y-2.5">
              <div className="flex gap-1 md:flex-col md:pr-2">
                <Button
                  size="XS"
                  theme="light"
                  onClick={() => handleMoveMacro(index, "up", macro.id)}
                  disabled={index === 0 || actionLoadingId !== null}
                  LeadingIcon={ArrowUpIcon}
                  aria-label={m.macros_aria_move_up({ name: macro.name })}
                />
                <Button
                  size="XS"
                  theme="light"
                  onClick={() => handleMoveMacro(index, "down", macro.id)}
                  disabled={index === macros.length - 1 || actionLoadingId !== null}
                  LeadingIcon={ArrowDownIcon}
                  aria-label={m.macros_aria_move_down({ name: macro.name })}
                />
              </div>

              <div className="order-first flex w-full min-w-0 flex-col justify-center md:order-none md:ml-2 md:w-auto md:flex-1">
                <h3 className="truncate text-sm leading-5 font-medium text-ink">{macro.name}</h3>
                <p className="mt-1 overflow-hidden text-xs text-ink-subtle">
                  <span className="flex flex-col items-start gap-1">
                    {macro.steps.map((step, stepIndex) => {
                      const StepIcon = stepIndex === 0 ? ArrowRightIcon : ArrowElbowDownRightIcon;

                      return (
                        <span key={`step-${stepIndex}`} className="inline-flex items-center">
                          <StepIcon className="mr-1 h-3 w-3 shrink-0 text-ink-faint" />
                          <span className="rounded-md bg-column px-2 py-0.5 ring-1 ring-line ring-inset">
                            {(Array.isArray(step.modifiers) && step.modifiers.length > 0) ||
                            (Array.isArray(step.keys) && step.keys.length > 0) ? (
                              <>
                                {Array.isArray(step.modifiers) &&
                                  step.modifiers.map((modifier, idx) => (
                                    <Fragment key={`mod-${idx}`}>
                                      <span className="font-medium text-ink-muted">
                                        {modifierLabels[modifier] || modifier}
                                      </span>
                                      {idx < step.modifiers.length - 1 && (
                                        <span className="text-ink-faint">&nbsp;+&nbsp;</span>
                                      )}
                                    </Fragment>
                                  ))}

                                {Array.isArray(step.modifiers) &&
                                  step.modifiers.length > 0 &&
                                  Array.isArray(step.keys) &&
                                  step.keys.length > 0 && (
                                    <span className="text-ink-faint">&nbsp;+&nbsp;</span>
                                  )}

                                {Array.isArray(step.keys) &&
                                  step.keys.map((key, idx) => (
                                    <Fragment key={`key-${idx}`}>
                                      <span className="font-medium text-accent-ink">
                                        {keyLabel(selectedKeyboard, key)}
                                      </span>
                                      {idx < step.keys.length - 1 && (
                                        <span className="text-ink-faint">&nbsp;+&nbsp;</span>
                                      )}
                                    </Fragment>
                                  ))}
                              </>
                            ) : (
                              <span className="font-medium text-ink-subtle">
                                {m.macros_delay_only()}
                              </span>
                            )}
                            {step.delay !== DEFAULT_DELAY && (
                              <span className="ml-1 text-ink-faint">({step.delay}ms)</span>
                            )}
                          </span>
                        </span>
                      );
                    })}
                  </span>
                </p>
              </div>

              <div className="ml-auto flex shrink-0 items-center gap-1 md:ml-4">
                <Button
                  size="XS"
                  className="text-danger-ink"
                  theme="light"
                  LeadingIcon={TrashIcon}
                  onClick={() => {
                    setMacroToDelete(macro);
                    setShowDeleteConfirm(true);
                  }}
                  disabled={actionLoadingId !== null}
                  aria-label={m.macros_aria_delete({ name: macro.name })}
                />
                <Button
                  size="XS"
                  theme="light"
                  LeadingIcon={CopyIcon}
                  onClick={() => handleDuplicateMacro(macro)}
                  disabled={actionLoadingId !== null}
                  aria-label={m.macros_aria_duplicate({ name: macro.name })}
                />
                <Button
                  size="XS"
                  theme="light"
                  LeadingIcon={PencilSimpleLineIcon}
                  text={m.macros_edit_button()}
                  onClick={() => navigate(`${macro.id}/edit`)}
                  disabled={actionLoadingId !== null}
                  aria-label={m.macros_aria_edit({ name: macro.name })}
                />
              </div>
            </div>
          ))}
        </SettingsSection>

        <ConfirmDialog
          open={showDeleteConfirm}
          onClose={() => {
            setShowDeleteConfirm(false);
            setMacroToDelete(null);
          }}
          title={m.macros_confirm_delete_title()}
          description={m.macros_confirm_delete_description({ name: macroToDelete?.name || "" })}
          variant="danger"
          confirmText={m.delete()}
          onConfirm={handleDeleteMacro}
          isConfirming={actionLoadingId === macroToDelete?.id}
        />
      </>
    ),
    [
      macros,
      showDeleteConfirm,
      macroToDelete?.name,
      macroToDelete?.id,
      actionLoadingId,
      handleDeleteMacro,
      handleMoveMacro,
      selectedKeyboard,
      handleDuplicateMacro,
      navigate,
    ],
  );

  return (
    <>
      <SettingsPageHeader
        title={m.macros_title()}
        description={m.macros_create_first_description()}
        action={
          macros.length > 0 ? (
            <Button
              size="SM"
              theme="primary"
              text={isMaxMacrosReached ? m.macros_max_reached() : m.macros_add_new_macro()}
              onClick={() => navigate("add")}
              disabled={isMaxMacrosReached}
              aria-label={m.macros_aria_add_new()}
            />
          ) : undefined
        }
      />

      {macros.length === 0
        ? initialized &&
          !loading && (
            <LinkCards>
              <LinkCard
                to="add"
                title={m.macros_add_new_macro()}
                description={m.macros_create_first_headline()}
                art={<MacroArt />}
              />
            </LinkCards>
          )
        : MacroList}

      {initialized && !loading && presets.length > 0 && (
        <SettingsSection
          title={m.macros_presets_title()}
          description={m.macros_presets_description()}
        >
          <div className="flex flex-wrap gap-2">
            {presets.map(preset => (
              <Button
                key={preset.name}
                size="SM"
                theme="light"
                LeadingIcon={PlusIcon}
                text={preset.name}
                disabled={isMaxMacrosReached || actionLoadingId !== null}
                onClick={() => handleAddPreset(preset)}
              />
            ))}
          </div>
        </SettingsSection>
      )}
    </>
  );
}
