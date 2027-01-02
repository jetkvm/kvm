import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";

import { chromium } from "playwright";
import { rolldown } from "rolldown";

const bundle = await rolldown({
  input: fileURLToPath(new URL("../src/hooks/mouseMotion.ts", import.meta.url)),
});
const { output } = await bundle.generate({ format: "iife", name: "motion" });
await bundle.close();
const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN });
try {
  const page = await browser.newPage();
  await page.route("**/*", route =>
    route.fulfill({ contentType: "text/html", body: '<video style="margin-left:40px"></video>' }),
  );
  await page.clock.install({ time: new Date("2026-01-01T00:00:00Z") });
  await page.clock.pauseAt(new Date("2026-01-01T01:00:00Z"));

  async function setup(url, options = {}) {
    await page.goto(url);
    await page.addScriptTag({ content: output[0].code });
    await page.evaluate(options => {
      const { mode = "absolute", localControl = true } = options;
      const video = document.querySelector("video");
      const x = video.getBoundingClientRect().left;
      const controller = new AbortController();
      const sent = [];
      let locked = false;
      Object.defineProperty(document, "pointerLockElement", { get: () => (locked ? video : null) });
      // WebRTCVideo registers the release before the movement listener.
      document.addEventListener(
        "pointerlockchange",
        () => {
          if (!locked) sent.push("release");
        },
        { signal: controller.signal },
      );
      const send = (e, sample = e, wasLocked = locked) => {
        if (e.pointerType === "touch") return;
        if (wasLocked || mode === "relative")
          sent.push([sample.movementX, sample.movementY, sample.buttons]);
        else sent.push([e.type, sample.offsetX, sample.buttons]);
      };
      const cancelPosition = motion.listenForMouseMotion(video, send, {
        signal: controller.signal,
        mode,
        localControl,
      });
      window.touchDrag = x => {
        cancelPosition?.();
        send({ type: "touch", offsetX: x, buttons: 1 });
      };
      video.addEventListener("wheel", () => sent.push("wheel"));
      window.take = () => sent.splice(0);
      window.stopListening = () => controller.abort();
      window.lock = (value, notify = true) => {
        locked = value;
        if (notify) document.dispatchEvent(new Event("pointerlockchange"));
      };
      window.emit = (type, dx, buttons = 0, dy = 0, pointerType = "mouse") =>
        video.dispatchEvent(
          new PointerEvent(type, {
            pointerType,
            isPrimary: true,
            clientX: x + dx,
            movementX: dx,
            movementY: dy,
            buttons,
          }),
        );
      window.move = (dx, buttons = 0, dy = 0) => {
        for (const type of ["pointerrawupdate", "pointermove", "mousemove"]) {
          emit(type, dx, buttons, dy);
        }
      };
    }, options);
  }

  await setup("http://localhost");
  const take = () => page.evaluate(() => window.take());
  await page.evaluate(() => {
    move(10);
    move(12);
    move(14);
  });
  assert.deepEqual(await take(), [["pointerrawupdate", 10, 0]]);
  await page.clock.runFor(5);
  assert.deepEqual(await take(), [["pointerrawupdate", 14, 0]]);
  await page.evaluate(() => {
    move(17);
    emit("pointerdown", 18, 1);
    move(20, 1);
    move(21, 1);
    emit("pointermove", 21, 3);
    move(24, 3);
    emit("pointerup", 26);
    emit("pointerrawupdate", 28, 0, 0, "pen");
    emit("pointermove", 28, 0, 0, "pen");
    emit("pointermove", 30, 0, 0, "touch");
  });
  await page.clock.runFor(10);
  assert.deepEqual(await take(), [
    ["pointerdown", 18, 1],
    ["pointerrawupdate", 20, 1],
    ["pointermove", 21, 3],
    ["pointerup", 26, 0],
    ["pointermove", 28, 0],
  ]);

  await page.evaluate(() => {
    lock(true);
    // Some browsers expose raw events but only report distance in mousemove.
    emit("pointerrawupdate", 0);
    emit("mousemove", -1, 0, 2);
    emit("pointerrawupdate", 0);
    emit("mousemove", 3, 0, 2);
    emit("wheel", 0);
    move(7, 0, -4);
    move(-5, 0, 2);
    emit("pointerdown", 0, 1);
    move(9, 1, 2);
    move(1, 1, -3);
    emit("pointerup", 0);
  });
  assert.deepEqual(await take(), [
    [-1, 2, 0],
    [3, 2, 0],
    "wheel",
    [2, -2, 0],
    [0, 0, 1],
    [10, -1, 1],
    [0, 0, 0],
  ]);

  await page.evaluate(() => {
    emit("pointerdown", 0, 1);
    move(99, 1, -3);
    lock(false);
    move(31);
    move(32);
    window.dispatchEvent(new Event("blur"));
    move(34);
    move(35);
    stopListening();
    move(36);
  });
  await page.clock.runFor(10);
  assert.deepEqual(await take(), [
    [0, 0, 1],
    [99, -3, 1],
    "release",
    ["pointerrawupdate", 31, 0],
    ["pointerrawupdate", 34, 0],
  ]);

  // A browser can expose raw events but only deliver pointermove for a
  // particular move. Send its position once and ignore the matching mousemove.
  await setup("http://localhost");
  await page.evaluate(() => {
    emit("pointermove", 12);
    emit("mousemove", 12);
  });
  await page.clock.runFor(5);
  assert.deepEqual(await take(), [["pointermove", 12, 0]]);

  // A queued absolute move must not release a newer touch drag.
  await setup("http://localhost");
  await page.evaluate(() => {
    move(10);
    emit("pointerrawupdate", 20);
    emit("pointerdown", 30, 1, 0, "touch");
    touchDrag(30);
    emit("pointermove", 20);
    emit("mousemove", 20);
    emit("pointerrawupdate", 35);
    touchDrag(40);
    emit("pointerup", 40, 0, 0, "touch");
    emit("pointermove", 35);
    emit("pointerrawupdate", 45);
    emit("pointercancel", 50, 0, 0, "touch");
    emit("pointermove", 45);
  });
  await page.clock.runFor(5);
  assert.deepEqual(await take(), [
    ["pointerrawupdate", 10, 0],
    ["touch", 30, 1],
    ["touch", 40, 1],
  ]);

  await page.evaluate(() => {
    move(10);
    emit("pointerrawupdate", 15);
    emit("pointerdown", 20, 1, 0, "pen");
    emit("pointermove", 22, 1, 0, "pen");
    emit("pointerup", 25, 0, 0, "pen");
    emit("pointermove", 15);
  });
  await page.clock.runFor(5);
  assert.deepEqual(await take(), [
    ["pointerrawupdate", 10, 0],
    ["pointerdown", 20, 1],
    ["pointermove", 22, 1],
    ["pointerup", 25, 0],
  ]);

  // Relative mode must forward every delta after unlock, even before React
  // has had a chance to replace the listeners.
  await setup("http://localhost", { mode: "relative" });
  await page.evaluate(() => {
    lock(true);
    move(7, 0, -2);
    move(2, 0, 3);
    lock(false, false);
    move(3, 0, 4);
    document.dispatchEvent(new Event("pointerlockchange"));
    move(-8, 0, -1);
    move(4, 0, 2);
    lock(true);
    emit("pointerrawupdate", 0);
    emit("mousemove", 2, 0, 6);
  });
  assert.deepEqual(await take(), [
    [7, -2, 0],
    [2, 3, 0],
    [3, 4, 0],
    "release",
    [-8, -1, 0],
    [4, 2, 0],
    [2, 6, 0],
  ]);

  // Under lock a chord can arrive through pointermove and mousemove.
  // Only the latter should contribute to fallback travel.
  await page.evaluate(() => {
    emit("pointerdown", 0, 1);
    emit("pointermove", 6, 3, -3);
    emit("mousemove", 6, 3, -3);
    emit("pointerup", 0);
  });
  assert.deepEqual(await take(), [
    [0, 0, 1],
    [0, 0, 3],
    [6, -3, 3],
    [0, 0, 0],
  ]);

  // The actual lock can change before pointerlockchange arrives.
  await page.evaluate(() => {
    lock(false);
    lock(true, false);
    move(7, 0, -4);
    move(-1, 0, 2);
    document.dispatchEvent(new Event("pointerlockchange"));
  });
  await page.clock.runFor(5);
  assert.deepEqual(await take(), ["release", [7, -4, 0], [-1, 2, 0]]);

  // Cloud and watch sessions use mousemove even in a secure context.
  // Plain LAN HTTP lacks raw events even when the viewer has control.
  for (const [url, localControl] of [
    ["http://localhost", false],
    ["http://device.test", true],
  ]) {
    await setup(url, { localControl });
    await page.evaluate(() => {
      move(12);
      move(15);
      lock(true);
      move(4, 0, -2);
    });
    assert.deepEqual(await take(), [
      ["mousemove", 12, 0],
      ["mousemove", 15, 0],
      [4, -2, 0],
    ]);
  }

  // Firefox and Safari on macOS report no button for a click that mouse
  // software makes.
  for (const localControl of [false, true]) {
    await setup("http://localhost", { localControl });
    const down = (button, buttons) => [["pointerdown", button, buttons]];
    const up = (button, buttons) => [["pointerup", button, buttons]];
    const move = (button, buttons) => [
      ["pointerrawupdate", -1, buttons],
      ["pointermove", button, buttons],
      ["mousemove", 0, buttons],
    ];
    const steps = [
      [down(2, 0), 2],
      [move(-1, 0), 2],
      [up(2, 0), 0],
      [move(-1, 0), 0],
      [down(1, 1), 5],
      [up(1, 1), 1],
      [up(0, 0), 0],
      // Another button goes down and stays down during the release.
      [down(2, 0), 2],
      [move(0, 1), 3],
      [move(2, 1), 1],
      [up(0, 0), 0],
      [down(2, 0), 2],
      [[["pointerup", 2, 0, "body"]], 2],
      [move(-1, 0), 0],
      [down(2, 0), 2],
      [[["blur"]], 2],
      [move(-1, 0), 0],
    ];
    const states = await page.evaluate(steps => {
      let state = 0;
      return steps.map(([events]) => {
        for (const [type, button, buttons, target = "video"] of events) {
          if (type === "blur") window.dispatchEvent(new Event(type));
          else
            document
              .querySelector(target)
              .dispatchEvent(
                new PointerEvent(type, { pointerType: "mouse", button, buttons, bubbles: true }),
              );
        }
        return (state = take().at(-1)?.[2] ?? state);
      });
    }, steps);
    assert.deepEqual(
      states,
      steps.map(([, expected]) => expected),
    );
  }
} finally {
  await browser.close();
}
