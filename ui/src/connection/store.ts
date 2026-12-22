import { create } from "zustand";

import { appendPoint, toPoint, type Point, type RawSample } from "./quality";

interface ConnectionStatsState {
  peerConnection: RTCPeerConnection | null;
  last: RawSample | null;
  points: Point[];
  start: (peerConnection: RTCPeerConnection) => void;
  reset: () => void;
  append: (sample: RawSample) => void;
}

export const useConnectionStatsStore = create<ConnectionStatsState>(set => ({
  peerConnection: null,
  last: null,
  points: [],
  start: peerConnection =>
    set(state =>
      state.peerConnection === peerConnection ? state : { peerConnection, last: null, points: [] },
    ),
  reset: () => set({ peerConnection: null, last: null, points: [] }),
  append: sample =>
    set(state => {
      const point = state.last && toPoint(state.last, sample);
      return { last: sample, points: point ? appendPoint(state.points, point) : state.points };
    }),
}));
