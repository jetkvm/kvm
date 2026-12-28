import { type ReactNode, useLayoutEffect, useRef, useState } from "react";

const videoWidth = 1120;

export function VideoFrame({ children }: { children: ReactNode }) {
  const frame = useRef<HTMLDivElement>(null);
  const [zoom, setZoom] = useState(0.5);

  useLayoutEffect(() => {
    const element = frame.current;
    if (!element) return;
    const fit = () => setZoom(element.offsetWidth / videoWidth);
    const observer = new ResizeObserver(fit);
    observer.observe(element);
    fit();
    return () => observer.disconnect();
  }, []);

  return (
    <div ref={frame} className="aspect-video w-full overflow-hidden rounded-lg ring-1 ring-line">
      <div className="relative aspect-video" style={{ width: videoWidth, zoom }}>
        {children}
      </div>
    </div>
  );
}
