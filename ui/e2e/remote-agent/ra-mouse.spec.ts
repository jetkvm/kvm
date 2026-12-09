import { test, expect, type Page } from "@playwright/test";
import { callJsonRpc, sendAbsMouseMove, sendWheel, waitForWebRTCReady } from "../helpers";
import { type MouseEvent as RAMouseEvent } from "./remote-agent";
import { agent, registerSharedSession, setUsbDevicesAndWait } from "./shared";

test.describe.configure({ mode: "serial" });

let sharedPage: Page;
registerSharedSession(page => (sharedPage = page));

async function usbDevices() {
  return (await callJsonRpc(sharedPage, "getUsbDevices")) as Record<string, boolean>;
}

async function restoreUsbDevices(original: Record<string, boolean>) {
  if (JSON.stringify(await usbDevices()) === JSON.stringify(original)) return;
  await setUsbDevicesAndWait(original, ["keyboard", "absolute_mouse"]);
}

// The host agent opens a new input device up to 500 ms after it lists it, so
// the first reports after a mouse change can be lost.
async function relativeMoveReachesHost() {
  await expect(async () => {
    const events = await agent!.expectMouseMove(async () => {
      await callJsonRpc(sharedPage, "relMouseReport", { dx: 8, dy: 0, buttons: 0 });
    }, 2000);
    expect(events.some(ev => ev.type === "mouse_move_rel")).toBe(true);
  }).toPass({ timeout: 30_000 });
}

test.describe("Remote Host Agent: mouse", () => {
  // ═══════════════════════════════════════════
  // MOUSE
  // ═══════════════════════════════════════════

  test("mouse: movement, corners, rapid input, and position values", async () => {
    // Default 60s can be eaten by priming retries; keep headroom for the rest.
    test.setTimeout(90_000);

    // A previous test can leave the host pointer at the center. Wait until at
    // least one priming move is visible before clearing events; otherwise the
    // first asserted center move can be a no-op and produce no Linux input event.
    // Re-send on timeout — a batch sent right after session churn can be lost.
    await expect(async () => {
      await agent!.expectMouseMove(async () => {
        await sendAbsMouseMove(sharedPage, 0, 0);
        await sendAbsMouseMove(sharedPage, 32767, 32767);
        await sendAbsMouseMove(sharedPage, 0, 0);
      }, 3000);
    }).toPass({ timeout: 20_000 });
    await agent!.clearAllEvents();

    // Center movement
    let events = await agent!.expectMouseMove(async () => {
      await sendAbsMouseMove(sharedPage, 16384, 16384);
    });
    expect(events.length).toBeGreaterThan(0);
    expect(events.filter(ev => ev.type === "mouse_move_abs").length).toBeGreaterThan(0);

    // Corner movements
    for (const pos of [
      { x: 0, y: 0, label: "top-left" },
      { x: 32767, y: 0, label: "top-right" },
      { x: 32767, y: 32767, label: "bottom-right" },
      { x: 0, y: 32767, label: "bottom-left" },
    ]) {
      events = await agent!.expectMouseMove(async () => {
        await sendAbsMouseMove(sharedPage, pos.x, pos.y);
      });
      expect(events.length, `No mouse events for ${pos.label}`).toBeGreaterThan(0);
    }

    // Rapid diagonal movement
    await agent!.clearMouseEvents();
    for (let i = 0; i < 10; i++) {
      const v = Math.floor((i / 10) * 32767);
      await sendAbsMouseMove(sharedPage, v, v);
    }
    await new Promise(r => setTimeout(r, 50));

    const rapidEvents = await agent!.getMouseEvents();
    const moveEvents = rapidEvents.filter(
      ev => ev.type === "mouse_move_abs" || ev.type === "mouse_move_rel",
    );
    expect(moveEvents.length).toBeGreaterThanOrEqual(5);

    // Position value verification
    await agent!.clearMouseEvents();
    await sendAbsMouseMove(sharedPage, 16384, 16384);
    await new Promise(r => setTimeout(r, 50));

    const centerEvents = await agent!.getMouseEvents();
    const absEvents = centerEvents.filter(ev => ev.type === "mouse_move_abs");
    if (absEvents.length > 0) {
      const last = absEvents[absEvents.length - 1];
      expect(last.x + last.y).toBeGreaterThan(0);
    }
  });

  test("mouse: multi-button combinations (hold left, press right)", async () => {
    const BTN_LEFT = 0x110; // 272
    const BTN_RIGHT = 0x111; // 273

    // Move mouse to a stable position first
    await sendAbsMouseMove(sharedPage, 16384, 16384);
    await new Promise(r => setTimeout(r, 100));

    let successes = 0;
    const attempts = 20;

    for (let i = 0; i < attempts; i++) {
      await agent!.clearMouseEvents();

      // Press left button (buttons bitmask: 1 = left)
      await sendAbsMouseMove(sharedPage, 16384, 16384, 1);
      await new Promise(r => setTimeout(r, 100));

      // While holding left, press right button (buttons bitmask: 3 = left + right)
      await sendAbsMouseMove(sharedPage, 16384, 16384, 3);
      await new Promise(r => setTimeout(r, 100));

      // Release right button, left still held (buttons bitmask: 1 = left)
      await sendAbsMouseMove(sharedPage, 16384, 16384, 1);
      await new Promise(r => setTimeout(r, 100));

      // Release all buttons (buttons bitmask: 0)
      await sendAbsMouseMove(sharedPage, 16384, 16384, 0);
      await new Promise(r => setTimeout(r, 150));

      const events = await agent!.getMouseEvents();
      const buttonEvents = events.filter(ev => ev.type === "mouse_button");

      // We expect to see button events for both left and right buttons
      const leftPress = buttonEvents.find(ev => ev.code === BTN_LEFT && ev.value === 1);
      const rightPress = buttonEvents.find(ev => ev.code === BTN_RIGHT && ev.value === 1);
      const rightRelease = buttonEvents.find(ev => ev.code === BTN_RIGHT && ev.value === 0);
      const leftRelease = buttonEvents.find(ev => ev.code === BTN_LEFT && ev.value === 0);

      if (leftPress && rightPress && rightRelease && leftRelease) {
        successes++;
      }
    }

    // All attempts must succeed — button state changes must be reliably delivered
    expect(successes, `Multi-button succeeded ${successes}/${attempts} times`).toBe(attempts);
  });

  // ═══════════════════════════════════════════
  // MOUSE: BLUR DOES NOT JUMP TO TOP-LEFT (#392)
  // ═══════════════════════════════════════════

  test("mouse: window blur releases buttons without moving cursor (#392)", async () => {
    // Move mouse to center of the video element via a real mousemove event
    // so that useMouse's lastAbsPos is updated through the normal code path.
    const video = sharedPage.locator("video");
    const box = await video.boundingBox();
    expect(box).not.toBeNull();

    const centerX = box!.x + box!.width / 2;
    const centerY = box!.y + box!.height / 2;

    // Move to center — this triggers the real absMouseMoveHandler
    await sharedPage.mouse.move(centerX, centerY);
    await new Promise(r => setTimeout(r, 100));

    // Clear events, then dispatch blur
    await agent!.clearMouseEvents();
    await sharedPage.evaluate(() => window.dispatchEvent(new Event("blur")));
    await new Promise(r => setTimeout(r, 200));

    // Collect any mouse events that were sent on blur
    const events = await agent!.getMouseEvents();
    const absEvents = events.filter(ev => ev.type === "mouse_move_abs");

    // If any abs mouse events were sent, none should be at (0, 0)
    for (const ev of absEvents) {
      expect(
        ev.x > 100 || ev.y > 100,
        `Blur should not move cursor to origin, got (${ev.x}, ${ev.y})`,
      ).toBe(true);
    }
  });

  // ═══════════════════════════════════════════
  // MOUSE: BACK/FORWARD BUTTONS (4 & 5)
  // ═══════════════════════════════════════════

  test("mouse: back and forward buttons via absolute mouse", async () => {
    const BTN_SIDE = 0x113;
    const BTN_EXTRA = 0x114;

    for (const { buttons, btnCode, label } of [
      { buttons: 0x08, btnCode: BTN_SIDE, label: "back (button 4)" },
      { buttons: 0x10, btnCode: BTN_EXTRA, label: "forward (button 5)" },
    ]) {
      await agent!.clearMouseEvents();

      await sendAbsMouseMove(sharedPage, 16384, 16384, buttons);
      await new Promise(r => setTimeout(r, 50));
      await sendAbsMouseMove(sharedPage, 16384, 16384, 0);
      await new Promise(r => setTimeout(r, 50));

      const deadline = Date.now() + 3000;
      let found = false;
      while (Date.now() < deadline) {
        const events = await agent!.getMouseEvents();
        if (events.some(ev => ev.type === "mouse_button" && ev.code === btnCode)) {
          found = true;
          break;
        }
        await new Promise(r => setTimeout(r, 50));
      }
      expect(found, `${label} should be received by host`).toBe(true);
    }
  });

  // ═══════════════════════════════════════════
  // MOUSE: WHEEL SCROLL (VERTICAL + HORIZONTAL)
  // ═══════════════════════════════════════════

  test("mouse: vertical and horizontal wheel scroll", async () => {
    const REL_WHEEL = 0x08;
    const REL_HWHEEL = 0x06;

    // Vertical scroll
    await agent!.clearMouseEvents();
    await sendWheel(sharedPage, 1, 0);
    const vWheel = await agent!.waitForMouseEvent(
      ev => ev.type === "mouse_move_rel" && ev.code === REL_WHEEL,
      3000,
    );
    expect(vWheel.length, "Vertical wheel event should be received").toBeGreaterThan(0);
    expect(vWheel[0].value, "Positive wheelY scrolls up").toBe(1);

    // Horizontal scroll
    await agent!.clearMouseEvents();
    await sendWheel(sharedPage, 0, 1);
    const hWheel = await agent!.waitForMouseEvent(
      ev => ev.type === "mouse_move_rel" && ev.code === REL_HWHEEL,
      3000,
    );
    expect(hWheel.length, "Horizontal wheel event should be received").toBeGreaterThan(0);
    expect(hWheel[0].value, "Positive wheelX scrolls right").toBe(1);

    // Both axes simultaneously
    await agent!.clearMouseEvents();
    await sendWheel(sharedPage, -1, 1);
    const bothV = await agent!.waitForMouseEvent(
      ev => ev.type === "mouse_move_rel" && ev.code === REL_WHEEL,
      3000,
    );
    expect(bothV.length, "Vertical wheel in combined event").toBeGreaterThan(0);
    expect(bothV[0].value, "Negative wheelY scrolls down").toBe(-1);
    const bothEvents = await agent!.getMouseEvents();
    const bothH = bothEvents.filter(ev => ev.type === "mouse_move_rel" && ev.code === REL_HWHEEL);
    expect(bothH.length, "Horizontal wheel in combined event").toBeGreaterThan(0);
    expect(bothH[0].value, "Positive wheelX scrolls right").toBe(1);
  });

  test("mouse: buttons and wheel on the relative mouse", async () => {
    test.setTimeout(120_000);
    const BTN_LEFT = 0x110;
    const BTN_RIGHT = 0x111;
    const BTN_SIDE = 0x113;
    const BTN_EXTRA = 0x114;
    const REL_WHEEL = 0x08;
    const REL_HWHEEL = 0x06;
    const original = await usbDevices();

    const buttonEvents = async (sequence: number[]) => {
      await agent!.clearMouseEvents();
      for (const buttons of sequence) {
        await callJsonRpc(sharedPage, "relMouseReport", { dx: 0, dy: 0, buttons });
      }
      let events: number[][] = [];
      await expect
        .poll(
          async () => {
            events = (await agent!.getMouseEvents())
              .filter(ev => ev.type === "mouse_button")
              .map(ev => [ev.code, ev.value]);
            return events.length;
          },
          { timeout: 3000 },
        )
        .toBeGreaterThanOrEqual(sequence.length);
      return events;
    };

    try {
      await setUsbDevicesAndWait({ ...original, absolute_mouse: false, relative_mouse: true }, [
        "keyboard",
        "relative_mouse",
      ]);
      await relativeMoveReachesHost();

      expect(await buttonEvents([1, 3, 1, 0]), "hold left, press right").toEqual([
        [BTN_LEFT, 1],
        [BTN_RIGHT, 1],
        [BTN_RIGHT, 0],
        [BTN_LEFT, 0],
      ]);
      expect(await buttonEvents([0x08, 0, 0x10, 0]), "back and forward").toEqual([
        [BTN_SIDE, 1],
        [BTN_SIDE, 0],
        [BTN_EXTRA, 1],
        [BTN_EXTRA, 0],
      ]);

      await agent!.clearMouseEvents();
      await sendWheel(sharedPage, 1, 0);
      const vWheel = await agent!.waitForMouseEvent(
        ev => ev.type === "mouse_move_rel" && ev.code === REL_WHEEL,
        3000,
      );
      expect(vWheel[0].value, "Positive wheelY scrolls up").toBe(1);

      await agent!.clearMouseEvents();
      await sendWheel(sharedPage, 0, 1);
      const hWheel = await agent!.waitForMouseEvent(
        ev => ev.type === "mouse_move_rel" && ev.code === REL_HWHEEL,
        3000,
      );
      expect(hWheel[0].value, "Positive wheelX scrolls right").toBe(1);
    } finally {
      await restoreUsbDevices(original);
    }
  });

  test("mouse: relative mode gives the target computer the relative mouse only", async () => {
    test.setTimeout(120_000);
    const REL_X = 0x00;
    const original = await usbDevices();
    try {
      await sharedPage.goto("/settings/mouse", { waitUntil: "networkidle" });
      await waitForWebRTCReady(sharedPage);
      await sharedPage.getByTestId("mouse-mode-relative").click();
      await agent!.waitForInputDevices(["keyboard", "relative_mouse"], 30_000);
      expect(await usbDevices()).toEqual({
        ...original,
        absolute_mouse: false,
        relative_mouse: true,
      });

      let moves: RAMouseEvent[] = [];
      const deadline = Date.now() + 10_000;
      while (moves.length === 0 && Date.now() < deadline) {
        await agent!.clearMouseEvents();
        await callJsonRpc(sharedPage, "relMouseReport", { dx: 10, dy: 0, buttons: 0 });
        moves = await agent!
          .waitForMouseEvent(ev => ev.type === "mouse_move_rel" && ev.code === REL_X, 2000)
          .catch(() => []);
      }
      expect(moves.length, "the target computer gets a relative move").toBeGreaterThan(0);
      expect(moves[0].value).toBe(10);

      await expect(sharedPage.getByTestId("mouse-mode-absolute")).toBeEnabled({ timeout: 30_000 });
      await sharedPage.getByTestId("mouse-mode-absolute").click();
      await agent!.waitForInputDevices(["keyboard", "absolute_mouse"], 30_000);
      expect(await usbDevices()).toEqual(original);
      await expect(async () => {
        const events = await agent!.expectMouseMove(async () => {
          await sendAbsMouseMove(sharedPage, 0, 0);
          await sendAbsMouseMove(sharedPage, 32767, 32767);
        }, 2000);
        expect(events.some(ev => ev.type === "mouse_move_abs")).toBe(true);
      }).toPass({ timeout: 30_000 });
    } finally {
      await restoreUsbDevices(original);
      await sharedPage.goto("/", { waitUntil: "networkidle" });
      await waitForWebRTCReady(sharedPage);
    }
  });
});
