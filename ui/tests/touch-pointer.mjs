import assert from "node:assert/strict";
import { mock } from "node:test";
import { fileURLToPath } from "node:url";

import { rolldown } from "rolldown";

const bundle = await rolldown({
  input: fileURLToPath(new URL("../src/hooks/touchPointer.ts", import.meta.url)),
});
const { output } = await bundle.generate({ format: "esm" });
await bundle.close();
const { createTouchPointer } = await import(
  `data:text/javascript;base64,${Buffer.from(output[0].code).toString("base64")}`
);

mock.timers.enable({ apis: ["setTimeout"] });
const sent = [];
const take = () => sent.splice(0);
const start = () => {
  take();
  return createTouchPointer((x, y, buttons) => sent.push([x, y, buttons]));
};

let touch = start();
touch.move(100, 200, 0);
touch.move(100, 200, 1);
touch.move(150, 250, 1);
touch.move(150, 250, 0);
assert.deepEqual(take(), [
  [100, 200, 0],
  [100, 200, 1],
  [150, 250, 1],
  [150, 250, 0],
]);

touch = start();
touch.move(16000, 16000, 0);
take();
touch.wheel(-1, 0);
const [down, first] = take();
assert.deepEqual(down, [16000, 16000, 1]);
assert.ok(first[1] < 16000 && first[0] === 16000 && first[2] === 1, "scrolling down swipes up");
mock.timers.tick(100);
touch.wheel(-1, 0);
const [second] = take();
assert.ok(second[1] < first[1], "a scroll within the idle time continues the swipe");
touch.move(16010, 16010, 0);
assert.deepEqual(take(), [], "a hover does not end the swipe");
mock.timers.tick(150);
assert.deepEqual(take(), [[second[0], second[1], 0]]);
touch.wheel(0, 1);
assert.ok(take()[1][0] < 16010, "scrolling right swipes left");
touch.lift();
take();

for (let i = 0; i < 40; i++) touch.wheel(1, 0);
const swipes = take();
assert.ok(swipes.every(([x, y]) => x >= 1000 && x <= 31767 && y >= 1000 && y <= 31767));
assert.ok(swipes.filter(([, , buttons]) => buttons === 0).length > 1, "restarts at the border");
touch.move(5000, 5000, 1);
assert.deepEqual(
  take()
    .slice(-2)
    .map(([, , buttons]) => buttons),
  [0, 1],
);
touch.wheel(1, 0);
assert.deepEqual(take(), [], "no swipe while a button is down");

touch = start();
touch.move(300, 400, 2);
touch.move(300, 400, 0);
assert.deepEqual(take(), [[300, 400, 1]]);
touch.wheel(1, 0);
mock.timers.tick(549);
assert.deepEqual(take(), []);
mock.timers.tick(1);
assert.deepEqual(take(), [[300, 400, 0]]);
touch.wheel(1, 0);
assert.equal(take().length, 2, "a swipe works again after the long press");
mock.timers.tick(150);
take();
mock.timers.tick(5000);
assert.deepEqual(take(), []);

touch.move(300, 400, 2);
touch.lift();
mock.timers.tick(5000);
assert.deepEqual(take(), [
  [300, 400, 1],
  [300, 400, 0],
]);

touch = start();
touch.move(100, 200, 1);
touch.lift();
touch.lift();
assert.deepEqual(
  take(),
  [
    [100, 200, 1],
    [100, 200, 0],
  ],
  "lift releases a held button once",
);
console.log("touch pointer gestures: OK");
