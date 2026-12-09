import { ArrowLeftIcon } from "@phosphor-icons/react/ArrowLeft";
import { createContext, useContext, useEffect, useRef, type ReactNode } from "react";

import { Button } from "@components/Button";
import { m } from "@localizations/messages.js";

export const SettingsPageIconContext = createContext<ReactNode>(null);

export function SettingsPageHeader({
  title,
  description,
  action,
  onBack,
}: {
  title: string | ReactNode;
  description?: string | ReactNode;
  action?: ReactNode;
  onBack?: () => void;
}) {
  const icon = useContext(SettingsPageIconContext);
  const headingRef = useRef<HTMLHeadingElement>(null);

  useEffect(() => {
    if (document.activeElement?.matches("input, textarea, select")) return;
    headingRef.current?.focus({ preventScroll: true });
  }, []);

  return (
    <header className="flex stagger-after items-center justify-between gap-x-4 select-none">
      <div className="flex min-w-0 items-center gap-x-3">
        {onBack ? (
          <div className="-mr-1.5 -ml-1.5 shrink-0">
            <Button
              size="XS"
              theme="blank"
              LeadingIcon={ArrowLeftIcon}
              aria-label={m.back()}
              onClick={onBack}
            />
          </div>
        ) : (
          icon
        )}
        <div className="min-w-0">
          <h1
            ref={headingRef}
            tabIndex={-1}
            className="text-xl leading-7 font-semibold tracking-[-0.02em] text-ink outline-none md:text-[19px] md:leading-6"
          >
            {title}
          </h1>
          {description && (
            <div className="text-sm leading-5 text-ink-subtle md:text-[13px]">{description}</div>
          )}
        </div>
      </div>
      {action && <div className="shrink-0">{action}</div>}
    </header>
  );
}
