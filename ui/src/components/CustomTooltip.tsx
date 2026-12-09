import Card from "@components/Card";

export interface CustomTooltipProps {
  payload: { payload: { at: number; value: number | null }; unit: string }[];
}

export default function CustomTooltip({ payload }: CustomTooltipProps) {
  const entry = payload?.[0];
  if (!entry || entry.payload.value === null) return null;
  const { at, value } = entry.payload;

  return (
    <Card>
      <div className="px-2 py-1.5 text-black dark:text-white">
        <div className="text-[13px] font-semibold">{new Date(at).toLocaleTimeString()}</div>
        <div className="flex items-center gap-x-1">
          <div className="h-[2px] w-2 bg-blue-700" />
          <span className="text-[13px]">
            {Math.round(value * 10) / 10}
            {entry.unit}
          </span>
        </div>
      </div>
    </Card>
  );
}
