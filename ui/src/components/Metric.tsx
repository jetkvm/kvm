import { GridCard } from "@components/Card";
import MetricsChart from "@components/MetricsChart";
import { series, type Metric as MetricName, type Point } from "@/connection/quality";
import { m } from "@localizations/messages.js";

function mean(values: number[]) {
  if (values.length === 0) return undefined;
  return Math.round(values.reduce((total, value) => total + value, 0) / values.length);
}

export function Metric({
  title,
  description,
  points,
  metric,
  minTop,
  unit,
}: {
  title: string;
  description: string;
  points: Point[];
  metric: MetricName;
  minTop: number;
  unit: string;
}) {
  const data = series(points, metric);
  const values = data.map(point => point.value).filter(value => value !== null);

  return (
    <div className="space-y-2" data-metric={metric}>
      <div className="space-y-0.5">
        <div className="text-base font-semibold text-black dark:text-white">{title}</div>
        <div className="text-sm text-slate-700 dark:text-slate-300">{description}</div>
      </div>

      <GridCard>
        <div className="flex h-[127px] w-full items-center justify-center text-sm text-slate-500">
          {values.length === 0 ? (
            <p className="text-slate-700 dark:text-slate-300">{m.metric_waiting_for_data()}</p>
          ) : (
            <MetricsChart data={data} minTop={minTop} unit={unit} referenceValue={mean(values)} />
          )}
        </div>
      </GridCard>
    </div>
  );
}
