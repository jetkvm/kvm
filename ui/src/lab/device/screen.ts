const width = 1920;
const height = 1080;

function draw(context: CanvasRenderingContext2D) {
  const sky = context.createLinearGradient(0, 0, width, height);
  sky.addColorStop(0, "#1e3a8a");
  sky.addColorStop(0.55, "#4338ca");
  sky.addColorStop(1, "#0f172a");
  context.fillStyle = sky;
  context.fillRect(0, 0, width, height);

  context.fillStyle = "rgba(15, 23, 42, 0.72)";
  context.fillRect(0, 0, width, 44);
  context.fillStyle = "#e2e8f0";
  context.font = "600 20px system-ui, sans-serif";
  context.textBaseline = "middle";
  context.textAlign = "left";
  context.fillText("Activities", 24, 22);
  context.textAlign = "center";
  context.fillText(
    new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" }),
    width / 2,
    22,
  );

  const left = 360;
  const top = 180;
  const windowWidth = 1200;
  const windowHeight = 680;
  context.fillStyle = "#0b1120";
  context.beginPath();
  context.roundRect(left, top, windowWidth, windowHeight, 14);
  context.fill();
  context.fillStyle = "#1e293b";
  context.beginPath();
  context.roundRect(left, top, windowWidth, 48, [14, 14, 0, 0]);
  context.fill();
  ["#f87171", "#fbbf24", "#4ade80"].forEach((color, index) => {
    context.fillStyle = color;
    context.beginPath();
    context.arc(left + 30 + index * 26, top + 24, 8, 0, Math.PI * 2);
    context.fill();
  });
  context.fillStyle = "#94a3b8";
  context.font = "18px system-ui, sans-serif";
  context.textAlign = "center";
  context.fillText("user@target-computer: ~", left + windowWidth / 2, top + 24);

  context.textAlign = "left";
  context.font = "22px ui-monospace, monospace";
  const lines = [
    ["#4ade80", "user@target-computer:~$ uname -sr"],
    ["#e2e8f0", "Linux 6.12.0"],
    ["#4ade80", "user@target-computer:~$ uptime"],
    ["#e2e8f0", " up 12 days, 4:31, 1 user, load average: 0.08, 0.12, 0.10"],
    ["#4ade80", `user@target-computer:~$ ${Date.now() % 1000 < 500 ? "▌" : ""}`],
  ];
  lines.forEach(([color, text], index) => {
    context.fillStyle = color;
    context.fillText(text, left + 28, top + 92 + index * 34);
  });

  context.fillStyle = "rgba(226, 232, 240, 0.55)";
  context.font = "16px system-ui, sans-serif";
  context.textAlign = "right";
  context.fillText("Simulated target computer. JetKVM lab device.", width - 24, height - 24);
}

export function createScreen() {
  const canvas = document.createElement("canvas");
  canvas.width = width;
  canvas.height = height;
  const context = canvas.getContext("2d");
  if (!context) throw new Error("The lab screen needs a 2D canvas");
  draw(context);
  window.setInterval(() => draw(context), 500);
  return canvas.captureStream(30).getVideoTracks()[0];
}
