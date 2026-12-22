import { WarningIcon } from "@phosphor-icons/react/Warning";

import EmptyCard from "@components/EmptyCard";
import { m } from "@localizations/messages.js";

export default function NotFoundPage() {
  return (
    <div className="h-full w-full">
      <div className="flex h-full items-center justify-center">
        <div className="w-full max-w-2xl">
          <EmptyCard
            IconElm={WarningIcon}
            headline={m.not_found()}
            description={m.page_not_found_description()}
          />
        </div>
      </div>
    </div>
  );
}
