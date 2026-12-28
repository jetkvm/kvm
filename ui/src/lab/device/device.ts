import { keys } from "@/keyboardMappings";
import { CLOUD_API } from "@/ui.config";
import { HID_RPC_MESSAGE_TYPES } from "@hooks/hidRpc";
import { hidKeyBufferSize } from "@hooks/stores";

import { keyboardLayout } from "./layouts";
import { netbirdConnected, scenarios } from "./scenarios";
import { createScreen } from "./screen";
import { createDeviceState, deviceId } from "./state";
import { createWireguard } from "./wireguard";

interface SignalingClient {
  deliver(data: string): void;
  close(code: number): void;
}

interface RpcError {
  code: number;
  message: string;
  data?: string;
}

type Params = Record<string, unknown>;
type Handler = (params: Params) => unknown;

const rebootMs = 4000;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const isRecord = (value: unknown): value is Params =>
  typeof value === "object" && value !== null && !Array.isArray(value);

export function createLabDevice(scenario: string) {
  const state = createDeviceState();
  scenarios[scenario]?.(state);
  const { values } = state;
  const afterReboot = "lab:after-reboot";
  const rebooted = window.sessionStorage.getItem(afterReboot);
  window.sessionStorage.removeItem(afterReboot);
  if (rebooted) {
    state.setup = true;
    state.loggedIn = true;
  }
  if (rebooted === "updated") {
    values.getUpdateStatus = {
      ...(values.getUpdateStatus as Params),
      appUpdateAvailable: false,
      systemUpdateAvailable: false,
    };
  }

  const rpcChannels = new Set<(data: string) => void>();
  const sessions = new Set<SignalingClient>();
  let downUntil = 0;
  let screen: MediaStreamTrack | null = null;
  let downloadTimer = 0;
  let updateTimer = 0;
  let rebootTimer = 0;
  let loginTimer = 0;
  let tlsTimer = 0;
  let netbirdTimer = 0;
  let tokenCount = 0;

  const isDown = () => Date.now() < downUntil;

  const emit = (method: string, params: unknown) => {
    const data = JSON.stringify({ jsonrpc: "2.0", method, params });
    for (const send of rpcChannels) send(data);
  };

  const merge = (getter: string, patch: Params) => {
    values[getter] = { ...(values[getter] as Params), ...patch };
  };

  const apiAccessState = () => {
    const { enabled, mcpEnabled, personControl } = values.getApiAccess as Params;
    return { enabled, mcpEnabled: enabled && mcpEnabled, personControl };
  };

  const setAccess = (patch: Params) => {
    merge("getApiAccess", patch);
    emit("apiAccessState", apiAccessState());
  };

  const reboot = () => {
    if (state.setup) window.sessionStorage.setItem(afterReboot, "rebooted");
    emit("willReboot", {});
    rebootTimer = window.setTimeout(() => {
      downUntil = Date.now() + rebootMs;
      for (const client of [...sessions]) client.close(1006);
    }, 300);
    return null;
  };

  const update = () => {
    const steps = ["appDownloadProgress", "appVerificationProgress", "appUpdateProgress"];
    let tick = 0;
    window.clearInterval(updateTimer);
    updateTimer = window.setInterval(() => {
      const step = steps[Math.floor(tick / 5)];
      if (!step) {
        window.clearInterval(updateTimer);
        merge("getUpdateStatus", { appUpdateAvailable: false, systemUpdateAvailable: false });
        reboot();
        window.sessionStorage.setItem(afterReboot, "updated");
        return;
      }
      state.otaState = {
        ...state.otaState,
        updating: true,
        appUpdatePending: true,
        [step]: ((tick % 5) + 1) / 5,
      };
      emit("otaState", state.otaState);
      tick++;
    }, 400);
    return null;
  };

  const setNetbird = (patch: Params) => {
    window.clearTimeout(netbirdTimer);
    const { enabled, managementURL } = values.getNetbirdStatus as Params;
    values.getNetbirdStatus = {
      enabled,
      managementURL,
      hasStoredState: false,
      state: "needs-login",
      ...patch,
    };
    emit("netbirdStatus", values.getNetbirdStatus);
  };

  const actions: Record<string, Handler> = {
    ...createWireguard(values, state),
    reboot,
    tryUpdate: update,
    tryUpdateComponents: update,
    setVideoSleepMode: ({ duration }) => merge("getVideoSleepMode", { duration }),
    setDCPowerState: ({ enabled }) => merge("getDCPowerState", { isOn: enabled }),
    setDCRestoreState: ({ state: restoreState }) => merge("getDCPowerState", { restoreState }),
    setWakeOnLanDevices: ({ params }) => {
      values.getWakeOnLanDevices = (params as Params).devices;
    },
    setKeyboardMacros: ({ params }) => {
      values.getKeyboardMacros = (params as Params).macros;
    },
    setTailscaleEnabled: ({ enabled }) => {
      const loggedIn = Boolean((values.getTailscaleStatus as Params).self);
      merge("getTailscaleStatus", {
        enabled,
        hasStoredState: loggedIn,
        running: Boolean(enabled) && loggedIn,
        backendState: !enabled ? "Stopped" : loggedIn ? "Running" : "NeedsLogin",
      });
    },
    setTailscaleExitNode: ({ enabled }) =>
      merge("getTailscaleStatus", { exitNode: { enabled, approved: false } }),
    setTailscaleControlURL: ({ controlURL }) =>
      merge("getTailscaleStatus", {
        controlURL: controlURL || "https://controlplane.tailscale.com",
      }),
    logoutTailscale: () =>
      merge("getTailscaleStatus", {
        running: false,
        backendState: "NeedsLogin",
        tailnet: "",
        self: null,
        certDomains: [],
      }),
    loginTailscale: () => {
      merge("getTailscaleStatus", { authURL: "https://login.tailscale.com/a/1a2b3c4d5e6f" });
      const after = state.tailscaleAfterLogin;
      if (!after) return;
      window.clearTimeout(loginTimer);
      loginTimer = window.setTimeout(() => {
        values.getTailscaleStatus = after;
        emit("tailscaleStatus", after);
      }, 5000);
    },
    setVNCEnabled: ({ enabled }) => {
      const { vncPassword } = values.getVNCState as Params;
      merge("getVNCState", { enabled: enabled && vncPassword, error: undefined });
      return values.getVNCState;
    },
    setVNCPassword: ({ password }) => {
      const { enabled } = values.getVNCState as Params;
      const vncPassword = password !== "";
      merge("getVNCState", { vncPassword, enabled: enabled && vncPassword });
      return values.getVNCState;
    },
    setNetbirdEnabled: ({ enabled }) => {
      const current = values.getNetbirdStatus as Params;
      const hasStoredState = current.state === "connected" || Boolean(current.hasStoredState);
      if (enabled && hasStoredState) setNetbird({ enabled, ...netbirdConnected() });
      else setNetbird({ enabled, hasStoredState, state: enabled ? "needs-login" : "stopped" });
    },
    loginNetbird: ({ setupKey }) => {
      if (setupKey) {
        setNetbird({ ...netbirdConnected(), loginEndsAt: undefined });
        return;
      }
      setNetbird({
        loginURL: "https://login.netbird.io/activate?user_code=WDJB-MJHT",
        loginCode: "WDJB-MJHT",
      });
      netbirdTimer = window.setTimeout(() => {
        setNetbird({ state: "connecting" });
        netbirdTimer = window.setTimeout(() => setNetbird(netbirdConnected()), 2000);
      }, 4000);
    },
    logoutNetbird: () => setNetbird({ enabled: true, state: "needs-login" }),
    setNetbirdManagementURL: ({ managementURL }) => {
      const { enabled, managementURL: previous } = values.getNetbirdStatus as Params;
      const next = managementURL || "https://api.netbird.io";
      if (next === previous) return;
      merge("getNetbirdStatus", { managementURL: next });
      setNetbird({ state: enabled ? "needs-login" : "stopped" });
    },
    getApiAccess: () => ({ ...(values.getApiAccess as Params), ...apiAccessState() }),
    setApiAccessEnabled: ({ enabled }) => setAccess({ enabled }),
    setMcpEnabled: ({ enabled }) => {
      if (!apiAccessState().enabled) throw new Error("API access is off");
      setAccess({ mcpEnabled: enabled });
    },
    setPersonControl: ({ held }) => setAccess({ personControl: held }),
    setExtraHostnames: ({ hostnames }) => {
      const names = (hostnames as string[]).map(name => name.toLowerCase().replace(/\.$/, ""));
      const bad = names.find(
        name => !/^[a-z0-9-]{1,63}(\.[a-z0-9-]{1,63})*$/.test(name) || /^[\d.]+$/.test(name),
      );
      if (bad !== undefined || names.length > 8) {
        const error: RpcError = {
          code: -32603,
          message: "Internal error",
          data:
            bad === undefined
              ? "at most 8 other names"
              : `"${bad}" is not a valid name: a name has letters, digits and hyphens in dot-separated labels of at most 63 characters, at most 127 characters in all, and is not an IP address`,
        };
        throw error;
      }
      values.getExtraHostnames = names;
      return names;
    },
    setTLSState: ({ state: next }) => {
      const { mode } = next as { mode: string };
      values.getTLSState = { mode, certificate: "", privateKey: "" };
      if (mode !== "tailscale") return;
      const domain = (values.getTailscaleStatus as { certDomains?: string[] }).certDomains?.[0];
      merge("getTLSState", { tailscale: { state: "getting", domain } });
      window.clearTimeout(tlsTimer);
      tlsTimer = window.setTimeout(() => {
        merge("getTLSState", { tailscale: { state: "on", domain } });
        emit("tlsState", values.getTLSState);
      }, 9000);
    },
    createApiToken: ({ name, role, client, expiresInDays }) => {
      const access = values.getApiAccess as { tokens: Params[] };
      const id = String(++tokenCount).padStart(16, "0");
      const expiresAt = expiresInDays
        ? new Date(Date.now() + Number(expiresInDays) * 86400000).toISOString()
        : null;
      merge("getApiAccess", {
        tokens: [...access.tokens, { id, name, role, client, lastUsedAt: null, expiresAt }],
      });
      return { id, token: "jetkvm_lab_0000000000000000000000000000" };
    },
    revokeApiToken: ({ id }) => {
      const access = values.getApiAccess as { tokens: Params[] };
      merge("getApiAccess", { tokens: access.tokens.filter(token => token.id !== id) });
    },
    setCloudUrl: ({ apiUrl, appUrl }) => merge("getCloudState", { url: apiUrl, appUrl }),
    startCloudAdoption: () => "lab-adoption-code",
    getKeyboardLayoutData: () => keyboardLayout(values.getKeyboardLayout as string),
    checkUsbDevices: () => values.checkUsbDevices ?? { fits: true, fixes: [] },
    setUsbDevices: ({ devices }) => {
      const usb = devices as Record<string, boolean>;
      values.getUsbDevices = usb;
      merge("getCameraState", { enabled: usb.camera, active: usb.camera });
      merge("getMicrophoneState", { enabled: usb.microphone, active: usb.microphone });
    },
    setUsbPointerType: ({ type }) => {
      values.getUsbPointerType = type;
    },
    mountWithStorage: ({ filename, mode }) => {
      values.getVirtualMediaState = {
        source: "Storage",
        mode,
        filename,
        url: null,
        path: `/userdata/jetkvm/images/${String(filename)}`,
        size: 2773874688,
      };
    },
    mountWithHTTP: ({ url, mode }) => {
      values.getVirtualMediaState = {
        source: "HTTP",
        mode,
        filename: String(url).split("/").pop(),
        url,
        path: null,
        size: 2773874688,
      };
    },
    unmountImage: () => {
      values.getVirtualMediaState = null;
    },
    deleteStorageFile: ({ filename }) => {
      const { files } = values.listStorageFiles as { files: { filename: string }[] };
      values.listStorageFiles = { files: files.filter(file => file.filename !== filename) };
    },
    startStorageFileUpload: ({ filename }) => {
      const { files } = values.listStorageFiles as { files: { filename: string; size: number }[] };
      if (files.some(file => file.filename === filename)) {
        const error: RpcError = {
          code: -32603,
          message: "Internal error",
          data: `file already exists: ${String(filename)}`,
        };
        throw error;
      }
      const partial = files.find(file => file.filename === `${String(filename)}.incomplete`);
      return { alreadyUploadedBytes: partial?.size ?? 0, dataChannel: "upload_lab" };
    },
    startStorageDownload: ({ filename }) => {
      const download = { status: "downloading", filename, size: 2773874688, received: 0 };
      values.getStorageDownloadState = download;
      window.clearInterval(downloadTimer);
      downloadTimer = window.setInterval(() => {
        const current = values.getStorageDownloadState as typeof download;
        const received = Math.min(current.received + current.size / 60, current.size);
        const done = received >= current.size;
        values.getStorageDownloadState = {
          ...current,
          received,
          status: done ? "done" : "downloading",
        };
        if (done) {
          window.clearInterval(downloadTimer);
          const { files } = values.listStorageFiles as { files: unknown[] };
          values.listStorageFiles = {
            files: [
              ...files,
              { filename, size: current.size, createdAt: new Date().toISOString() },
            ],
          };
        }
        emit("storageDownloadState", values.getStorageDownloadState);
      }, 500);
      return download;
    },
    cancelStorageDownload: () => {
      window.clearInterval(downloadTimer);
      values.getStorageDownloadState = { status: "cancelled", size: 0, received: 0 };
      emit("storageDownloadState", values.getStorageDownloadState);
    },
    formatStorage: () => merge("getStorageState", { filesystemMounted: true }),
    setNetworkSettings: ({ settings }) => {
      const next = settings as Params;
      values.getNetworkSettings = next;
      merge("getNetworkState", { hostname: next.hostname || `jetkvm-${deviceId}` });
      emit("networkState", values.getNetworkState);
      return next;
    },
    renewDHCPLease: () => null,
    sendWOLMagicPacket: () => null,
    testMqttConnection: () => ({ success: true }),
    deregisterDevice: () => merge("getCloudState", { connected: false, online: false }),
  };

  const set = (getter: string, params: Params) => {
    const current = values[getter];
    const [first, ...rest] = Object.values(params);
    const replaces = rest.length === 0 && (!isRecord(current) || typeof first === "object");
    values[getter] = replaces ? first : { ...(current as Params), ...params };
  };

  const call = (method: string, params: Params): unknown => {
    if (method in state.failures) throw state.failures[method];
    const action = actions[method];
    if (action) return action(params) ?? null;
    if (method in values) return values[method];
    if (method.startsWith("set")) {
      const getter = `get${method.slice(3)}`;
      if (getter in values) set(getter, params);
      return null;
    }
    console.warn(`[lab device] No answer for RPC method "${method}"`, params);
    const error: RpcError = { code: -32601, message: "Method not found" };
    throw error;
  };

  const answer = (data: string) => {
    const { id, method, params } = JSON.parse(data) as {
      id: number | string;
      method: string;
      params?: Params;
    };
    try {
      return JSON.stringify({ jsonrpc: "2.0", id, result: call(method, params ?? {}) });
    } catch (thrown) {
      const error: RpcError =
        thrown instanceof Error
          ? { code: -32603, message: "Internal error", data: thrown.message }
          : (thrown as RpcError);
      return JSON.stringify({ jsonrpc: "2.0", id, error });
    }
  };

  const load = (name: string) => {
    const fresh = createDeviceState();
    scenarios[name]?.(fresh);
    for (const key of Object.keys(values)) delete (values as Params)[key];
    Object.assign(values, fresh.values);
    Object.assign(state, fresh, { values });
    downUntil = 0;
    window.clearInterval(downloadTimer);
    window.clearInterval(updateTimer);
    window.clearTimeout(rebootTimer);
    window.clearTimeout(loginTimer);
    window.clearTimeout(tlsTimer);
    window.clearTimeout(netbirdTimer);
    for (const send of rpcChannels) {
      for (const [method, params] of connectEvents()) {
        send(JSON.stringify({ jsonrpc: "2.0", method, params }));
      }
    }
  };

  const connectEvents = (): [string, unknown][] => [
    ["apiAccessState", apiAccessState()],
    ["usbState", state.usbState],
    ["localVersion", values.getLocalVersion],
    ["deviceCapabilities", state.capabilities],
    ["otaState", state.otaState],
    ["videoInputState", values.getVideoState],
    ...(state.failsafe ? ([["failsafeMode", state.failsafe]] as [string, unknown][]) : []),
    ...(state.rebooting ? ([["willReboot", {}]] as [string, unknown][]) : []),
  ];

  const openRpc = (send: (data: string) => void) => {
    rpcChannels.add(send);
    for (const [method, params] of connectEvents()) {
      send(JSON.stringify({ jsonrpc: "2.0", method, params }));
    }
  };

  const attach = (channel: RTCDataChannel) => {
    const whenOpen = (opened: () => void) => {
      if (channel.readyState === "open") opened();
      else channel.addEventListener("open", opened, { once: true });
    };
    if (channel.label === "rpc") {
      const send = (data: string) => {
        if (channel.readyState === "open") channel.send(data);
      };
      whenOpen(() => openRpc(send));
      channel.addEventListener("close", () => rpcChannels.delete(send));
      channel.addEventListener("message", event => send(answer(event.data as string)));
    }
    if (channel.label === "hidrpc") {
      channel.binaryType = "arraybuffer";
      let modifier = 0;
      let down: number[] = [];
      channel.addEventListener("message", event => {
        const bytes = new Uint8Array(event.data as ArrayBuffer);
        if (bytes[0] === HID_RPC_MESSAGE_TYPES.Handshake) channel.send(bytes);
        if (bytes[0] === HID_RPC_MESSAGE_TYPES.KeyboardReport) {
          modifier = bytes[1] ?? 0;
          down = [...bytes.slice(2)].filter(key => key !== 0);
        } else if (bytes[0] === HID_RPC_MESSAGE_TYPES.KeypressReport) {
          const [, key, press] = bytes;
          if (key >= keys.ControlLeft && key <= keys.MetaRight) {
            const bit = 1 << (key - keys.ControlLeft);
            modifier = press ? modifier | bit : modifier & ~bit;
          } else {
            down = down.filter(held => held !== key);
            if (press) down.push(key);
          }
        } else {
          return;
        }
        const held = [...down.slice(-hidKeyBufferSize), 0, 0, 0, 0, 0, 0].slice(
          0,
          hidKeyBufferSize,
        );
        channel.send(new Uint8Array([HID_RPC_MESSAGE_TYPES.KeysDownState, modifier, ...held]));
      });
    }
    if (channel.label === "terminal") {
      const prompt = "\r\n[root@jetkvm:~]# ";
      whenOpen(() => channel.send(`JetKVM lab device${prompt}`));
      channel.addEventListener("message", event => {
        const text =
          typeof event.data === "string"
            ? event.data
            : new TextDecoder().decode(event.data as ArrayBuffer);
        if (text.startsWith("{")) return;
        channel.send(text === "\r" ? prompt : text);
      });
    }
  };

  const signaling = (client: SignalingClient) => {
    let peer: RTCPeerConnection | null = null;
    let queue = Promise.resolve();
    sessions.add(client);

    const handle = async (data: string) => {
      if (data === "ping") {
        client.deliver("pong");
        return;
      }
      const message = JSON.parse(data) as { type: string; data: unknown };
      if (message.type === "offer") {
        if (state.webrtcBlocked) return;
        peer?.close();
        const next = new RTCPeerConnection();
        peer = next;
        next.onicecandidate = ({ candidate }) => {
          if (candidate) {
            client.deliver(JSON.stringify({ type: "new-ice-candidate", data: candidate.toJSON() }));
          }
        };
        next.ondatachannel = ({ channel }) => attach(channel);
        const { sd } = message.data as { sd: string };
        await next.setRemoteDescription(JSON.parse(atob(sd)) as RTCSessionDescriptionInit);
        const video = next.getTransceivers().find(t => t.receiver.track.kind === "video");
        if (video) {
          screen ??= createScreen();
          screen.contentHint = "detail";
          video.direction = "sendonly";
          await video.sender.replaceTrack(screen);
        }
        await next.setLocalDescription(await next.createAnswer());
        client.deliver(
          JSON.stringify({ type: "answer", data: btoa(JSON.stringify(next.localDescription)) }),
        );
      }
      if (message.type === "new-ice-candidate") {
        await peer?.addIceCandidate(message.data as RTCIceCandidateInit);
      }
    };

    client.deliver(
      JSON.stringify({
        type: "device-metadata",
        data: { deviceVersion: (values.getLocalVersion as { appVersion: string }).appVersion },
      }),
    );

    return {
      receive(data: string) {
        queue = queue.then(() => handle(data)).catch(error => console.error("[lab device]", error));
      },
      close() {
        sessions.delete(client);
        peer?.close();
      },
    };
  };

  const directChannel = () => {
    const target = new EventTarget();
    const deliver = (data: string) => target.dispatchEvent(new MessageEvent("message", { data }));
    const channel = Object.assign(target, {
      label: "rpc",
      readyState: "open",
      send: (data: string) => {
        const reply = answer(data);
        queueMicrotask(() => deliver(reply));
      },
      close: () => rpcChannels.delete(deliver),
    });
    return { channel: channel as unknown as RTCDataChannel, open: () => openRpc(deliver) };
  };

  const cloud = async (request: Request, path: string) => {
    const { user, devices } = state.cloud;
    if (path === "me") return json(user);
    if (path === "devices") return json({ devices });
    const id = /^devices\/([^/]+)$/.exec(path)?.[1];
    const device = devices.find(candidate => candidate.id === id);
    if (!device) return json({ error: "Not found" }, 404);
    if (request.method === "PUT") {
      const { name } = (await request.json()) as { name: string };
      device.name = name;
    }
    if (request.method === "DELETE") {
      state.cloud.devices = devices.filter(candidate => candidate !== device);
    }
    return json({ device });
  };

  const http = async (request: Request): Promise<Response | null> => {
    const cloudRoot = new URL(`${CLOUD_API}/`, window.location.href).href;
    if (request.url.startsWith(cloudRoot))
      return cloud(request, request.url.slice(cloudRoot.length));
    const { origin, pathname } = new URL(request.url);
    const route = `${request.method} ${pathname}`;
    if (origin !== window.location.origin) return null;
    if (!/^\/(device|auth|cloud|storage|developer)(\/|$)/.test(pathname)) return null;
    if (isDown()) throw new TypeError("Failed to fetch");
    const body =
      request.method === "GET" ? {} : ((await request.json().catch(() => ({}))) as Params);

    switch (route) {
      case "GET /device/status":
        return json({ isSetup: state.setup, sku: "jetkvm-v2" });
      case "GET /device":
        if (!state.loggedIn) return json({ error: "Unauthorized" }, 401);
        return json({ authMode: state.authMode, deviceId, loopbackOnly: false });
      case "POST /device/setup":
        state.setup = true;
        state.loggedIn = true;
        state.authMode = body.localAuthMode === "password" ? "password" : "noPassword";
        return json({ message: "Device setup completed successfully" });
      case "POST /auth/login-local":
        if (body.password === "wrong") return json({ error: "Invalid password" }, 401);
        state.loggedIn = true;
        return json({ message: "Login successful" });
      case "POST /auth/logout":
        state.loggedIn = state.authMode === "noPassword";
        return json({ message: "Logout successful" });
      case "POST /auth/password-local":
      case "PUT /auth/password-local":
        state.authMode = "password";
        return json({ message: "Password set successfully" });
      case "DELETE /auth/local-password":
        state.authMode = "noPassword";
        return json({ message: "Password disabled successfully" });
      case "GET /cloud/state":
        return json(values.getCloudState);
      case "POST /cloud/register":
        merge("getCloudState", { connected: true, online: true });
        return json({ message: "Cloud registration successful" });
    }
    console.warn(`[lab device] No answer for ${route}`);
    return json({ error: "Not found" }, 404);
  };

  return { state, http, signaling, directChannel, isDown, load };
}

export type LabDevice = ReturnType<typeof createLabDevice>;
