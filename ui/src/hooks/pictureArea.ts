/** Black bar on each side, as a fraction of the video. */
export interface PictureArea {
  x: number;
  y: number;
}

export const FULL_AREA: PictureArea = { x: 0, y: 0 };

const WIDTH = 480;
const HEIGHT = 270;
const SAMPLE_MS = 500;
const BLACK = 20;
const MIN_LIT = 2;
const MIN_BAR = 0.01;

export function findPicture(
  rgba: Uint8ClampedArray,
  width: number,
  height: number,
): PictureArea | null {
  const columns = new Uint16Array(width);
  const rows = new Uint16Array(height);
  for (let y = 0, i = 0; y < height; y++) {
    for (let x = 0; x < width; x++, i += 4) {
      if (rgba[i] <= BLACK && rgba[i + 1] <= BLACK && rgba[i + 2] <= BLACK) continue;
      columns[x]++;
      rows[y]++;
    }
  }
  const bar = (lit: Uint16Array) => {
    const first = lit.findIndex(count => count >= MIN_LIT);
    if (first < 0) return null;
    let last = lit.length - 1;
    while (lit[last] < MIN_LIT) last--;
    return Math.min(first, lit.length - 1 - last) / lit.length;
  };
  const x = bar(columns);
  const y = bar(rows);
  return x === null || y === null ? null : { x, y };
}

// A mirrored screen fills one dimension of the video, so bars on both axes are
// dark content.
export function createPictureTracker() {
  let area: PictureArea | null = null;
  let previous: PictureArea | null = null;
  let upright: PictureArea | null = null;
  let sideways: PictureArea | null = null;

  return (found: PictureArea | null): PictureArea => {
    const settled =
      found &&
      previous &&
      Math.abs(found.x - previous.x) < MIN_BAR &&
      Math.abs(found.y - previous.y) < MIN_BAR;
    previous = found;
    if (!found || !settled) return area ?? FULL_AREA;
    if (Math.max(found.x, found.y) < MIN_BAR) return (area = FULL_AREA);
    if (area === FULL_AREA) {
      if (Math.min(found.x, found.y) >= MIN_BAR) return area;
    } else if (area && found.x >= area.x && found.y >= area.y) return area;
    if (found.x > found.y) area = upright = { x: Math.min(found.x, upright?.x ?? 1), y: 0 };
    else area = sideways = { x: 0, y: Math.min(found.y, sideways?.y ?? 1) };
    return area;
  };
}

export function watchPicture(video: HTMLVideoElement, onArea: (area: PictureArea) => void) {
  const context = new OffscreenCanvas(WIDTH, HEIGHT).getContext("2d", {
    willReadFrequently: true,
  });
  if (!context) return () => {};
  let track = createPictureTracker();
  const sample = () => {
    if (document.hidden || !video.videoWidth) return;
    context.drawImage(video, 0, 0, WIDTH, HEIGHT);
    onArea(track(findPicture(context.getImageData(0, 0, WIDTH, HEIGHT).data, WIDTH, HEIGHT)));
  };
  const restart = () => {
    track = createPictureTracker();
    onArea(FULL_AREA);
  };
  const timer = setInterval(sample, SAMPLE_MS);
  video.addEventListener("resize", restart);
  sample();
  return () => {
    clearInterval(timer);
    video.removeEventListener("resize", restart);
  };
}
