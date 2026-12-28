import { lazy, Suspense } from "react";

import { series, type Metric as MetricName, type Point } from "@/connection/quality";
import Card from "@components/Card";
import { m } from "@localizations/messages.js";

const MetricsChart = lazy(() => import("@components/MetricsChart"));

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
      <div className="px-1">
        <div className="text-[13px] leading-5 font-medium text-ink">{title}</div>
        <div className="text-[12.5px] leading-[18px] text-ink-subtle">{description}</div>
      </div>

      <Card className="overflow-hidden rounded-xl">
        <div className="flex h-[127px] w-full items-center justify-center text-[13px] text-ink-subtle">
          {values.length === 0 ? (
            <p>{m.metric_waiting_for_data()}</p>
          ) : (
            <Suspense>
              <MetricsChart data={data} minTop={minTop} unit={unit} referenceValue={mean(values)} />
            </Suspense>
          )}
        </div>
      </Card>
    </div>
  );
}
