import { useLayoutEffect, useState } from "react";

import ConnectionStatsSidebar from "@components/sidebar/connectionStats";
import type { Point, RawSample } from "@/connection/quality";
import { useConnectionStatsStore } from "@/connection/store";

import { Case, Flow } from "../../Case";

const wave = (index: number, base: number, swing: number) =>
  base + Math.sin(index / 3) * swing + Math.cos(index * 1.7) * swing * 0.4;

function history(change: Partial<Point>, seconds = 60): Point[] {
  const now = Date.now();
  return Array.from({ length: seconds }, (_, index) => ({
    at: now - (seconds - index) * 1000,
    rttMs: wave(index, 12, 3),
    jitterMs: wave(index, 2, 1),
    playbackDelayMs: wave(index, 9, 2),
    lossPercent: 0,
    fps: wave(index, 58, 2),
    kbps: wave(index, 2400, 500),
    bytes: 300_000,
    received: 240,
    lost: 0,
    decoded: 60,
    dropped: 0,
    ...change,
  }));
}

const sample = {
  relayed: false,
  remoteAddress: "192.168.1.50",
  codec: "H264",
  width: 1920,
  height: 1080,
} as RawSample;

function Stats({ points, relayed = false }: { points: Point[]; relayed?: boolean }) {
  const [ready, setReady] = useState(false);
  useLayoutEffect(() => {
    useConnectionStatsStore.setState({
      points,
      last: points.length > 0 ? { ...sample, relayed } : null,
    });
    setReady(true);
  }, [points, relayed]);
  return (
    <div className="flex h-[760px] w-full flex-col overflow-hidden rounded-xl ring-1 ring-line">
      {ready && <ConnectionStatsSidebar />}
    </div>
  );
}

const panel = { className: "", width: 400 };
const good = history({});
const slow = history({ rttMs: 240 });
const lossy = history({ lossPercent: 4, lost: 10 });
const uneven = history({ jitterMs: 45, playbackDelayMs: 80 });
const dropping = history({ decoded: 40, dropped: 20, fps: 38 });

export default function ConnectionStatsLab() {
  return (
    <Flow>
      <Case title="Measuring" {...panel}>
        <Stats points={[]} />
      </Case>
      <Case title="Good" {...panel}>
        <Stats points={good} />
      </Case>
      <Case title="Slow path, relayed" {...panel}>
        <Stats points={slow} relayed />
      </Case>
      <Case title="Packet loss" {...panel}>
        <Stats points={lossy} />
      </Case>
      <Case title="Uneven delivery" {...panel}>
        <Stats points={uneven} />
      </Case>
      <Case title="Browser drops frames" {...panel}>
        <Stats points={dropping} />
      </Case>
    </Flow>
  );
}
