import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";

import { rolldown } from "rolldown";

const bundle = await rolldown({
  input: fileURLToPath(new URL("../src/hooks/pictureArea.ts", import.meta.url)),
});
const { output } = await bundle.generate({ format: "esm" });
await bundle.close();
const { FULL_AREA, createPictureTracker, findPicture } = await import(
  `data:text/javascript;base64,${Buffer.from(output[0].code).toString("base64")}`
);

const W = 480;
const H = 270;
function frame(...boxes) {
  const rgba = new Uint8ClampedArray(W * H * 4).fill(5);
  for (const [left, top, right, bottom] of boxes)
    for (let y = top; y < bottom; y++) rgba.fill(200, (y * W + left) * 4, (y * W + right) * 4);
  return findPicture(rgba, W, H);
}
const upright = frame([180, 0, 300, 270]);
const sideways = frame([0, 27, 480, 243]);
const full = frame([0, 0, 480, 270]);
assert.deepEqual(upright, { x: 180 / W, y: 0 });
assert.deepEqual(sideways, { x: 0, y: 27 / H });
assert.deepEqual(full, { x: 0, y: 0 });
assert.equal(frame(), null);
assert.equal(frame([0, 100, 1, 101], [180, 0, 300, 270]).x, 180 / W, "a stray pixel is no picture");

const track = createPictureTracker();
const show = found => (track(found), track(found));
const dark = frame([220, 40, 260, 230]);
assert.equal(track(dark), FULL_AREA, "one frame is not enough");
assert.deepEqual(track(dark), { x: 220 / W, y: 0 }, "starts with what is visible");
assert.deepEqual(show(upright), upright, "grows");
assert.deepEqual(show(dark), upright, "a dark screen does not shrink it");
assert.deepEqual(show(null), upright, "nor does a black one");
assert.deepEqual(show(sideways), sideways, "follows a rotation");
assert.deepEqual(show(dark), sideways);
assert.deepEqual(show(upright), upright, "and back");
assert.equal(show(full), FULL_AREA);
assert.equal(show(dark), FULL_AREA, "a dark screen does not crop a full picture");
assert.deepEqual(show(upright), upright, "bars on one axis do");
console.log("picture area: OK");
