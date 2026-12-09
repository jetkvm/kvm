import React from "react";

import Card from "@components/Card";

interface Props {
  IconElm?: React.FC<{ className: string | undefined }>;
  headline: string;
  description?: string | React.ReactNode;
  BtnElm?: React.ReactNode;
}

export default function EmptyCard({ IconElm, headline, description, BtnElm }: Props) {
  return (
    <Card>
      <div className="flex min-h-[256px] w-full flex-col items-center justify-center gap-y-5 px-6 py-10 text-center">
        {IconElm && <IconElm className="size-8 text-ink-faint" />}
        <div className="grid max-w-sm gap-1">
          <h4 className="text-base font-semibold tracking-[-0.01em] text-ink">{headline}</h4>
          {description && <p className="text-sm text-balance text-ink-subtle">{description}</p>}
        </div>
        {BtnElm}
      </div>
    </Card>
  );
}
