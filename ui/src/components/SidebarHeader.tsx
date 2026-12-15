import { XIcon } from "@phosphor-icons/react/X";
import type { ReactNode } from "react";

import { Button } from "@components/Button";
import { m } from "@localizations/messages.js";

function CloseIcon({ className }: { className: string | undefined }) {
  return <XIcon className={className} weight="bold" />;
}

export default function SidebarHeader({
  title,
  action,
  onClose,
}: {
  title: string;
  action?: ReactNode;
  onClose: () => void;
}) {
  return (
    <div className="box-content flex h-12 shrink-0 items-center justify-between gap-x-3 pr-2.5 pl-5 md:h-[53px] md:border-b md:border-line">
      <h2 className="min-w-0 flex-1 truncate text-[15px] leading-6 font-semibold text-ink md:text-sm">
        {title}
      </h2>
      <div className="flex shrink-0 items-center gap-x-1">
        {action}
        <Button
          size="XS"
          theme="blank"
          LeadingIcon={CloseIcon}
          aria-label={m.close()}
          onClick={onClose}
        />
      </div>
    </div>
  );
}
