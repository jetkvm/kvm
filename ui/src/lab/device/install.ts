import type { LabDevice } from "./device";

declare global {
  interface Window {
    labDevice?: Promise<LabDevice>;
  }
}

const [marker, theme, scenario = "default", , ...entryState] = window.name.split(":");

const WEBRTC_GRACE_MS = 4000;

if (marker === "lab") {
  document.documentElement.classList.toggle("dark", theme === "dark");

  const usr: unknown = entryState.length ? JSON.parse(entryState.join(":")) : null;
  if (usr && !window.history.state) window.history.replaceState({ usr, key: "lab", idx: 0 }, "");

  const device = import("./device").then(module => module.createLabDevice(scenario));
  window.labDevice = device;

  const realFetch = window.fetch.bind(window);
  window.fetch = async (input, init) => {
    const response = await (await device).http(new Request(input, init));
    return response ?? realFetch(input, init);
  };

  class LabSocket extends EventTarget {
    readyState = 0;
    binaryType = "blob";
    bufferedAmount = 0;
    extensions = "";
    protocol = "";
    onopen: ((event: Event) => void) | null = null;
    onmessage: ((event: MessageEvent) => void) | null = null;
    onclose: ((event: CloseEvent) => void) | null = null;
    onerror: ((event: Event) => void) | null = null;
    readonly url: string;
    private readonly session: Promise<ReturnType<LabDevice["signaling"]> | null>;

    constructor(url: string) {
      super();
      this.url = url;
      this.session = device.then(labDevice => {
        if (this.readyState !== 0) return null;
        if (labDevice.isDown()) {
          this.finish(1006);
          return null;
        }
        this.readyState = 1;
        this.fire(new Event("open"));
        window.setTimeout(() => {
          void import("../direct").then(module => module.connectDirectWithoutWebRTC(labDevice));
        }, WEBRTC_GRACE_MS);
        return labDevice.signaling({
          deliver: data => {
            if (this.readyState === 1) this.fire(new MessageEvent("message", { data }));
          },
          close: code => this.close(code),
        });
      });
    }

    send(data: string) {
      void this.session.then(session => session?.receive(data));
    }

    close(code = 1000) {
      void this.session.then(session => session?.close());
      this.finish(code);
    }

    private finish(code: number) {
      if (this.readyState === 3) return;
      this.readyState = 3;
      this.fire(new CloseEvent("close", { code, wasClean: code === 1000 }));
    }

    private fire(event: Event) {
      const handler = this[`on${event.type}` as "onopen"];
      handler?.call(this, event);
      this.dispatchEvent(event);
    }
  }

  const navigation = (window as { navigation?: EventTarget }).navigation;
  navigation?.addEventListener("navigate", event => {
    const target = new URL((event as Event & { destination: { url: string } }).destination.url);
    if (target.protocol !== "https:" || window.location.protocol === "https:") return;
    if (target.hostname !== window.location.hostname) return;
    event.preventDefault();
    window.history.pushState(null, "", target.pathname + target.search);
    window.dispatchEvent(new PopStateEvent("popstate"));
  });

  Object.setPrototypeOf(LabSocket.prototype, window.WebSocket.prototype);

  window.WebSocket = new Proxy(window.WebSocket, {
    construct: (target, args: ConstructorParameters<typeof WebSocket>) =>
      String(args[0]).includes("/webrtc/signaling/")
        ? new LabSocket(String(args[0]))
        : new target(...args),
  });
}
