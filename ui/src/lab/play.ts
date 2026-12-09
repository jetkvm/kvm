import * as stores from "@hooks/stores";
import { useRTCStore, useSettingsStore } from "@hooks/stores";
import { useHostMediaStore } from "@hooks/useHostMedia";
import { loadKeyboardLayout } from "@hooks/useKeyboardLayout";

const POLL_MS = 50;
const LIMIT_MS = 4000;

export const pause = (ms: number) => new Promise(resolve => setTimeout(resolve, ms));

interface Store {
  getInitialState: () => object;
  setState: (state: object, replace: true) => void;
}

const isStore = (value: unknown): value is Store =>
  typeof value === "function" && "getInitialState" in value && "setState" in value;

const frameStorage = { getItem: () => null, setItem: () => undefined, removeItem: () => undefined };
useSettingsStore.persist.setOptions({ storage: frameStorage });

export const undo: (() => void)[] = [];

export async function startState(scenario: string) {
  for (const restore of undo.splice(0)) restore();
  for (const store of [...Object.values(stores), useHostMediaStore]) {
    if (isStore(store)) store.setState(store.getInitialState(), true);
  }
  const device = await window.labDevice;
  if (!device) return;
  device.load(scenario);
  loadKeyboardLayout().catch(error => console.error("[lab]", error));
}

export async function find<T extends HTMLElement = HTMLElement>(
  root: ParentNode,
  selector: string,
  text?: string,
): Promise<T> {
  const deadline = Date.now() + LIMIT_MS;
  for (;;) {
    const match = [...root.querySelectorAll<T>(selector)].find(
      element =>
        !text ||
        element.textContent?.includes(text) ||
        element.getAttribute("aria-label")?.includes(text),
    );
    if (match) return match;
    if (Date.now() > deadline) throw new Error(`No ${selector} with "${text ?? ""}"`);
    await pause(POLL_MS);
  }
}

export async function click(root: ParentNode, text: string, selector = "button, a") {
  (await find(root, selector, text)).click();
}

export async function holdRpc(method: string) {
  const deadline = Date.now() + LIMIT_MS;
  let channel = useRTCStore.getState().rpcDataChannel;
  while (!channel) {
    if (Date.now() > deadline) throw new Error("No RPC channel");
    await pause(POLL_MS);
    channel = useRTCStore.getState().rpcDataChannel;
  }
  const real: unknown = Reflect.get(channel, "send");
  const send = channel.send.bind(channel) as (data: string) => void;
  Reflect.set(channel, "send", (data: string) => {
    if ((JSON.parse(data) as { method?: string }).method !== method) send(data);
  });
  undo.push(() => Reflect.set(channel, "send", real));
}

export async function chooseFile(root: ParentNode, name: string, size: number) {
  const input = await find<HTMLInputElement>(root, "input[type=file]");
  const file = new File([], name);
  Object.defineProperty(file, "size", { value: size });
  Object.defineProperty(input, "files", { value: [file], configurable: true });
  input.dispatchEvent(new Event("change", { bubbles: true }));
}

export function holdUploads(bytesPerSecond: number) {
  class HeldUpload {
    upload: { onprogress: ((event: ProgressEvent) => void) | null } = { onprogress: null };
    onload: (() => void) | null = null;
    onerror: (() => void) | null = null;
    status = 0;
    statusText = "";
    open() {}
    abort() {}
    send() {
      window.setTimeout(() => {
        this.upload.onprogress?.(
          new ProgressEvent("progress", { lengthComputable: true, loaded: bytesPerSecond }),
        );
      }, 1000);
    }
  }
  const real = window.XMLHttpRequest;
  window.XMLHttpRequest = HeldUpload as unknown as typeof XMLHttpRequest;
  undo.push(() => {
    window.XMLHttpRequest = real;
  });
}

export async function fill(root: ParentNode, selector: string, value: string) {
  const input = await find<HTMLInputElement | HTMLTextAreaElement>(root, selector);
  const prototype = Object.getPrototypeOf(input) as object;
  Reflect.set(prototype, "value", value, input);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}
