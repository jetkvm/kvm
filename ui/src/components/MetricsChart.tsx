import {
  CartesianGrid,
  Line,
  LineChart,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";

import { getLocale } from "@localizations/runtime.js";
import CustomTooltip, { CustomTooltipProps } from "@components/CustomTooltip";
import { HISTORY_MS, type ChartPoint } from "@/connection/quality";

const MINUTE_MS = 60_000;

const axisTick = {
  fontFamily: "Inter",
  fontSize: "12px",
  fill: "rgba(107, 114, 128, 1)",
};

function niceTop(value: number) {
  const magnitude = 10 ** Math.floor(Math.log10(value));
  const step = [1, 2, 5, 10].find(candidate => candidate * magnitude >= value) ?? 10;
  return step * magnitude;
}

function minuteTicks(from: number, to: number) {
  const ticks: number[] = [];
  for (let tick = Math.ceil(from / MINUTE_MS) * MINUTE_MS; tick <= to; tick += MINUTE_MS) {
    ticks.push(tick);
  }
  return ticks;
}

export default function MetricsChart({
  data,
  minTop,
  unit,
  referenceValue,
}: {
  data: ChartPoint[];
  minTop: number;
  unit: string;
  referenceValue?: number;
}) {
  const end = data.at(-1)?.at ?? 0;
  const start = end - HISTORY_MS;
  const top = niceTop(Math.max(minTop, ...data.map(point => (point.value ?? 0) * 1.1)));

  return (
    <ResponsiveContainer width="100%" height="100%">
      <LineChart data={data} margin={{ top: 24, right: 8, left: 0, bottom: 0 }}>
        <CartesianGrid
          strokeDasharray={0}
          vertical={false}
          strokeLinecap="butt"
          stroke="rgba(30, 41, 59, 0.1)"
        />
        {referenceValue !== undefined && (
          <ReferenceLine
            y={referenceValue}
            strokeDasharray="3 3"
            strokeWidth={1}
            stroke="rgba(30, 41, 59, 0.3)"
          />
        )}
        <XAxis
          dataKey="at"
          type="number"
          domain={[start, end]}
          allowDataOverflow
          tick={axisTick}
          axisLine={{ stroke: "rgba(30, 41, 59, 0.3)" }}
          tickLine={{ stroke: "rgba(30, 41, 59, 0.3)" }}
          tickFormatter={at =>
            new Date(at).toLocaleString(getLocale() || "en-US", {
              hourCycle: "h23",
              hour: "numeric",
              minute: "2-digit",
            })
          }
          ticks={minuteTicks(start, end)}
        />
        <YAxis
          dataKey="value"
          axisLine={false}
          orientation="right"
          tick={axisTick}
          padding={{ top: 0, bottom: 0 }}
          tickLine={false}
          unit={unit}
          width="auto"
          domain={[0, top]}
          ticks={[0, top / 2, top]}
        />
        <Tooltip
          cursor={false}
          content={({ payload }) => (
            <CustomTooltip payload={payload as CustomTooltipProps["payload"]} />
          )}
        />
        <Line
          type="monotone"
          isAnimationActive={false}
          dataKey="value"
          stroke="rgb(29 78 216)"
          strokeLinecap="round"
          strokeWidth={2}
          unit={unit}
          dot={false}
        />
      </LineChart>
    </ResponsiveContainer>
  );
}
