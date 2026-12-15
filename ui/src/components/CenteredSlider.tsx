import { cx } from "@/cva.config";

const STEPS = 10;

export function CenteredSlider({
  value,
  min,
  max,
  center = 1,
  onChange,
  valueText,
  className,
}: {
  value: number;
  min: number;
  max: number;
  center?: number;
  onChange: (value: number) => void;
  valueText?: string;
  className?: string;
}) {
  const span = (position: number) => (position < 0 ? center - min : max - center);
  const position = Math.round(((value - center) / span(value - center)) * STEPS);

  return (
    <input
      type="range"
      min={-STEPS}
      max={STEPS}
      step={1}
      value={position}
      aria-valuetext={valueText}
      onChange={e => {
        const next = Number(e.target.value);
        onChange(Number((center + (next / STEPS) * span(next)).toFixed(3)));
      }}
      className={cx(
        "slider bg-[linear-gradient(var(--color-ink-faint),var(--color-ink-faint))] bg-size-[2px_100%] bg-center bg-no-repeat",
        className,
      )}
    />
  );
}
