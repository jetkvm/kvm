import { Panel } from "@components/Card";

export interface CustomTooltipProps {
  payload: { payload: { at: number; value: number | null }; unit: string }[];
}

export default function CustomTooltip({ payload }: CustomTooltipProps) {
  const entry = payload?.[0];
  if (!entry || entry.payload.value === null) return null;
  const { at, value } = entry.payload;

  return (
    <Panel className="rounded-lg">
      <div className="px-2 py-1.5 text-ink">
        <div className="text-[13px] font-semibold">{new Date(at).toLocaleTimeString()}</div>
        <div className="flex items-center gap-x-1">
          <div className="h-[2px] w-2 bg-accent" />
          <span className="text-[13px]">
            {Math.round(value * 10) / 10}
            {entry.unit}
          </span>
        </div>
      </div>
    </Panel>
  );
}
