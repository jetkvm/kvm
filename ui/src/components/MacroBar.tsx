import { CommandIcon } from "@solar-icons/react/linear/command";
import { motion } from "framer-motion";
import { useEffect, useRef } from "react";

import { cx } from "@/cva.config";
import { Button } from "@components/Button";
import Container from "@components/Container";
import ScrollFade from "@components/ScrollFade";
import { useHidStore, useMacrosStore } from "@hooks/stores";
import { useJsonRpc } from "@hooks/useJsonRpc";
import useKeyboard from "@hooks/useKeyboard";
import usePhoneLayout from "@hooks/usePhoneLayout";

type ExecuteMacro = ReturnType<typeof useKeyboard>["executeMacro"];

const stopActivationKeys = (event: React.KeyboardEvent) => {
  if (event.key === "Enter" || event.key === " ") event.stopPropagation();
};

export function MacroStrip({
  executeMacro,
  wrap,
  className,
}: {
  executeMacro: ExecuteMacro;
  wrap?: boolean;
  className?: string;
}) {
  const macros = useMacrosStore(state => state.macros);
  const scroll = useRef<HTMLDivElement>(null);

  if (macros.length === 0) return null;

  return (
    <div
      className={cx("relative flex min-w-0 rounded-lg bg-surface p-0.5", className)}
      data-testid="macro-strip"
      onKeyDown={stopActivationKeys}
      onKeyUp={stopActivationKeys}
    >
      <div
        ref={scroll}
        className={cx(
          "flex min-w-0 flex-1 items-center",
          wrap ? "flex-wrap" : "overflow-x-auto [scrollbar-width:none]",
        )}
        onWheel={
          wrap
            ? undefined
            : event => {
                if (event.deltaX === 0) event.currentTarget.scrollLeft += event.deltaY;
              }
        }
      >
        <span className="flex h-7 shrink-0 items-center pr-1.5 pl-2 text-ink-subtle">
          <CommandIcon className="size-[15px]" />
        </span>
        <span aria-hidden className="mr-0.5 h-4 w-px shrink-0 bg-line-strong" />
        {macros.map(macro => (
          <Button
            key={macro.id}
            aria-label={macro.name}
            size="XS"
            theme="blank"
            className="shrink-0"
            text={macro.name}
            onMouseDown={event => event.preventDefault()}
            onClick={() => executeMacro(macro.steps)}
          />
        ))}
      </div>
      {!wrap && <ScrollFade target={scroll} className="rounded-lg from-surface" />}
    </div>
  );
}

export default function MacroBar() {
  const { macros, initialized, loadMacros, setSendFn } = useMacrosStore();
  const keyboardOpen = useHidStore(state => state.isVirtualKeyboardEnabled);
  const { executeMacro } = useKeyboard();
  const { send } = useJsonRpc();
  const isPhone = usePhoneLayout();

  useEffect(() => {
    setSendFn(send);

    if (!initialized) {
      loadMacros();
    }
  }, [initialized, loadMacros, setSendFn, send]);

  if (macros.length === 0 || isPhone) {
    return null;
  }

  return (
    <motion.div
      initial={false}
      animate={keyboardOpen ? { height: 0, opacity: 0 } : { height: "auto", opacity: 1 }}
      transition={{ duration: 0.45, ease: [0.32, 0.72, 0, 1] }}
      className="shrink-0 overflow-hidden"
      inert={keyboardOpen}
    >
      <Container className="border-b border-line bg-column">
        <div className="flex py-2">
          <MacroStrip wrap executeMacro={executeMacro} />
        </div>
      </Container>
    </motion.div>
  );
}
