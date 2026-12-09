import { useEffect, useRef } from "react";

const FLOOR_DB = -60;
const FALL_DB_PER_SECOND = 40;
const SAMPLES = 1024;
const empty = { transform: "scaleX(0)" };

function peakDb(samples: Float32Array) {
  let peak = 0;
  for (const sample of samples) peak = Math.max(peak, Math.abs(sample));
  return peak > 0 ? Math.max(FLOOR_DB, 20 * Math.log10(peak)) : FLOOR_DB;
}

export function AudioLevel({
  track,
  label,
  testId,
}: {
  track: MediaStreamTrack;
  label: string;
  testId: string;
}) {
  const meter = useRef<HTMLDivElement>(null);
  const bar = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const context = new AudioContext();
    const source = context.createMediaStreamSource(new MediaStream([track]));
    const analyser = context.createAnalyser();
    analyser.fftSize = SAMPLES;
    source.connect(analyser);
    const resume = () => void context.resume();
    resume();
    document.addEventListener("click", resume, true);

    const samples = new Float32Array(SAMPLES);
    let level = FLOOR_DB;
    let shown = NaN;
    let shownDb = "";
    let last = performance.now();
    let frame = requestAnimationFrame(function draw(now) {
      analyser.getFloatTimeDomainData(samples);
      level = Math.max(peakDb(samples), level - (FALL_DB_PER_SECOND * (now - last)) / 1000);
      last = now;
      if (level !== shown) {
        shown = level;
        bar.current!.style.transform = `scaleX(${1 - level / FLOOR_DB})`;
        const db = level.toFixed(0);
        if (db !== shownDb) {
          shownDb = db;
          meter.current!.setAttribute("aria-valuenow", db);
        }
      }
      frame = requestAnimationFrame(draw);
    });

    return () => {
      cancelAnimationFrame(frame);
      document.removeEventListener("click", resume, true);
      source.disconnect();
      void context.close();
    };
  }, [track]);

  return (
    <div
      ref={meter}
      role="meter"
      aria-label={label}
      aria-valuemin={FLOOR_DB}
      aria-valuemax={0}
      aria-valuenow={FLOOR_DB}
      data-testid={testId}
      className="h-1 overflow-hidden rounded-full bg-slate-200 dark:bg-slate-700"
    >
      <div ref={bar} style={empty} className="h-full origin-left rounded-full bg-green-500" />
    </div>
  );
}
