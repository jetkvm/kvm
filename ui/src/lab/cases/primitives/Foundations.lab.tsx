import { Case } from "../../Case";

const scales = {
  slate: [
    "bg-slate-50",
    "bg-slate-100",
    "bg-slate-200",
    "bg-slate-300",
    "bg-slate-400",
    "bg-slate-500",
    "bg-slate-600",
    "bg-slate-700",
    "bg-slate-800",
    "bg-slate-900",
    "bg-slate-950",
  ],
  blue: [
    "bg-blue-50",
    "bg-blue-100",
    "bg-blue-200",
    "bg-blue-300",
    "bg-blue-400",
    "bg-blue-500",
    "bg-blue-600",
    "bg-blue-700",
    "bg-blue-800",
    "bg-blue-900",
    "bg-blue-950",
  ],
  red: [
    "bg-red-50",
    "bg-red-100",
    "bg-red-200",
    "bg-red-300",
    "bg-red-400",
    "bg-red-500",
    "bg-red-600",
    "bg-red-700",
    "bg-red-800",
    "bg-red-900",
    "bg-red-950",
  ],
  green: [
    "bg-green-50",
    "bg-green-100",
    "bg-green-200",
    "bg-green-300",
    "bg-green-400",
    "bg-green-500",
    "bg-green-600",
    "bg-green-700",
    "bg-green-800",
    "bg-green-900",
    "bg-green-950",
  ],
  yellow: [
    "bg-yellow-50",
    "bg-yellow-100",
    "bg-yellow-200",
    "bg-yellow-300",
    "bg-yellow-400",
    "bg-yellow-500",
    "bg-yellow-600",
    "bg-yellow-700",
    "bg-yellow-800",
    "bg-yellow-900",
    "bg-yellow-950",
  ],
};

const surfaces = [
  ["canvas", "bg-canvas"],
  ["column", "bg-column"],
  ["surface", "bg-surface"],
  ["surface-strong", "bg-surface-strong"],
  ["control", "bg-control"],
  ["accent", "bg-accent text-white"],
  ["danger", "bg-danger text-white"],
];

const type = [
  ["text-xs", "The quick brown fox jumps over the lazy dog"],
  ["text-sm", "The quick brown fox jumps over the lazy dog"],
  ["text-base", "The quick brown fox jumps over the lazy dog"],
  ["text-lg font-semibold", "The quick brown fox jumps over the lazy dog"],
  ["text-xl font-bold", "The quick brown fox jumps over the lazy dog"],
  ["text-3xl font-bold", "The quick brown fox"],
  ["font-mono text-sm", "02:00:5e:10:20:30 192.168.1.50"],
];

const radii = ["rounded-sm", "rounded-md", "rounded-lg", "rounded-xl", "rounded-full"];
const shadows = ["shadow-xs", "shadow-sm", "shadow-md", "shadow-xl"];

export default function FoundationsLab() {
  return (
    <>
      <Case title="Color scales" className="space-y-2">
        {Object.entries(scales).map(([name, classes]) => (
          <div key={name} className="flex items-center gap-2">
            <div className="w-14 text-xs">{name}</div>
            {classes.map(className => (
              <div key={className} className="text-center text-[10px] text-slate-500">
                <div className={`h-9 w-12 rounded-sm border border-slate-800/10 ${className}`} />
                {className.split("-")[2]}
              </div>
            ))}
          </div>
        ))}
      </Case>

      <Case title="Surfaces">
        {surfaces.map(([name, className]) => (
          <div
            key={name}
            className={`flex h-20 w-32 items-end rounded-md border border-slate-800/20 p-2 text-xs dark:border-slate-300/20 ${className}`}
          >
            {name}
          </div>
        ))}
      </Case>

      <Case title="Type" className="space-y-3">
        {type.map(([className, sample]) => (
          <div key={className} className="flex items-baseline gap-4">
            <code className="w-44 shrink-0 text-xs text-slate-500">{className}</code>
            <span className={className}>{sample}</span>
          </div>
        ))}
      </Case>

      <Case title="Radius and shadow">
        {radii.map(radius => (
          <div
            key={radius}
            className={`flex h-16 w-28 items-center justify-center border border-slate-800/20 bg-white text-xs dark:border-slate-300/20 dark:bg-slate-800 ${radius}`}
          >
            {radius}
          </div>
        ))}
        {shadows.map(shadow => (
          <div
            key={shadow}
            className={`flex h-16 w-28 items-center justify-center rounded-md bg-white text-xs dark:bg-slate-800 ${shadow}`}
          >
            {shadow}
          </div>
        ))}
      </Case>
    </>
  );
}
