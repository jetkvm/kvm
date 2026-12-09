import { useEffect } from "react";
import { CommandIcon } from "@solar-icons/react/linear/command";

import { useMacrosStore } from "@hooks/stores";
import useKeyboard from "@hooks/useKeyboard";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { useJsonRpc } from "@hooks/useJsonRpc";
import { Button } from "@components/Button";
import Container from "@components/Container";
import { cx } from "@/cva.config";

export default function MacroBar() {
  const { macros, initialized, loadMacros, setSendFn } = useMacrosStore();
  const { executeMacro } = useKeyboard();
  const { send } = useJsonRpc();
  const isPhone = usePhoneLayout();

  useEffect(() => {
    setSendFn(send);

    if (!initialized) {
      loadMacros();
    }
  }, [initialized, loadMacros, setSendFn, send]);

  if (macros.length === 0) {
    return null;
  }

  return (
    <Container className={cx("border-b border-line bg-column", isPhone && "px-2")}>
      <div className="flex py-2">
        <div className="flex flex-wrap items-center rounded-lg bg-surface p-0.5">
          <span className="flex h-7 items-center pr-1.5 pl-2 text-ink-subtle">
            <CommandIcon className="size-[18px]" />
          </span>
          <span aria-hidden className="mr-0.5 h-4 w-px bg-line-strong" />
          {macros.map(macro => (
            <Button
              key={macro.id}
              aria-label={macro.name}
              size="XS"
              theme="blank"
              text={macro.name}
              onClick={() => executeMacro(macro.steps)}
            />
          ))}
        </div>
      </div>
    </Container>
  );
}
