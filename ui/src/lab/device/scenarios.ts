import { type ExtraCaFile, extraCaFile } from "./extraCa";
import type { DeviceState } from "./state";

const merge = (state: DeviceState, getter: string, patch: Record<string, unknown>) => {
  state.values[getter] = { ...(state.values[getter] as Record<string, unknown>), ...patch };
};

const media = (state: DeviceState, on: boolean) => {
  merge(state, "getUsbDevices", { audio: on, camera: on, microphone: on });
  merge(state, "getAudioConfig", { enabled: on });
  merge(state, "getCameraState", { enabled: on, active: on });
  merge(state, "getMicrophoneState", { enabled: on, active: on });
  state.values.checkUsbDevices = { fits: true, fixes: [] };
};

const mediaInUse = (state: DeviceState) => {
  media(state, true);
  merge(state, "getCameraState", { streaming: true, width: 1280, height: 720, fps: 30 });
  merge(state, "getMicrophoneState", { hostListening: true });
};

const speakerNoRoom = (state: DeviceState, fixes: { device: string; enabled: boolean }[][]) => {
  media(state, true);
  merge(state, "getUsbDevices", { audio: false });
  merge(state, "getAudioConfig", { enabled: false });
  state.values.checkUsbDevices = { fits: false, fixes };
};

const extension = (state: DeviceState, id: string, getter?: string, patch = {}) => {
  state.values.getActiveExtension = id;
  if (getter) merge(state, getter, patch);
};

const extraCa = (state: DeviceState, tokens: string[], patch: Partial<ExtraCaFile> = {}) => {
  state.values.getExtraCA = extraCaFile(tokens, patch);
};

const wireguardKeys = [
  "7wC+wmmuhMq84y/W3caos4LeN4Fa0KxjxMerW5o4wGU=",
  "CjK/fQF8mnH7CUC/7YHHwDfAIp/ph5f6hITOYYGhfvg=",
  "Eldh8SflJibwLl0rhlMfrP0uUgCVLWjLw6BNdPgok7Y=",
  "m1v7mmq2gM8LoYC6ArVaK/jyym9aVjJj3U6DFZWxD4Q=",
];

const wireguard = (
  state: DeviceState,
  peers: { name?: string; endpoint?: string }[] = [{ endpoint: "vpn.example.com:51820" }],
  enabled = true,
) => {
  state.authMode = "password";
  state.wireguard = { since: Date.now() - 600_000, publicKey: wireguardKeys[0], error: "" };
  state.values.getWireguardSettings = {
    enabled,
    private_key: "********",
    addresses: ["10.8.0.5/24", "fd00:8::5/64"],
    peers: peers.map((peer, index) => ({
      name: peer.name ?? "",
      public_key: wireguardKeys[index + 1],
      endpoint: peer.endpoint ?? "",
      allowed_ips: ["10.8.0.0/24", "fd00:8::/64"],
      persistent_keepalive: peer.endpoint ? 25 : 0,
    })),
  };
};

export const netbirdConnected = () => ({
  hasStoredState: true,
  state: "connected",
  loginURL: undefined,
  dnsName: "jetkvm.netbird.cloud",
  ipv4: "100.92.0.7",
  ipv6: "fd00:4e42::7",
  loginEndsAt: new Date(Date.now() + 86400000).toISOString(),
});

const tailscaleLoggedOut = (backendState: string) => ({
  running: false,
  backendState,
  tailnet: "",
  self: null,
  certDomains: [],
});

const firstRun = (state: DeviceState) => {
  state.tailscaleAfterLogin = state.values.getTailscaleStatus as Record<string, unknown>;
  merge(state, "getTailscaleStatus", {
    enabled: false,
    running: false,
    backendState: "Stopped",
    hasStoredState: false,
    tailnet: "",
    self: null,
    certDomains: [],
  });
  merge(state, "getTLSState", { mode: "disabled" });
  merge(state, "getUpdateStatus", {
    remote: { appVersion: "0.5.13", systemVersion: "0.2.8" },
    appUpdateAvailable: true,
  });
};

const lf = { label: "LF (\\n)", value: "\n" };

const certificate = (state: DeviceState, cert: Record<string, unknown>) => {
  firstRun(state);
  state.values.getTailscaleStatus = state.tailscaleAfterLogin;
  const domain = (state.tailscaleAfterLogin as { certDomains?: string[] }).certDomains?.[0];
  merge(state, "getTLSState", { mode: "tailscale", tailscale: { domain, ...cert } });
};

export const scenarios: Record<string, (state: DeviceState) => void> = {
  default: () => undefined,
  "usb-not-attached": state => {
    state.usbState = "not attached";
  },
  "update-available": state =>
    merge(state, "getUpdateStatus", {
      remote: { appVersion: "0.5.13", systemVersion: "0.2.9" },
      appUpdateAvailable: true,
      systemUpdateAvailable: true,
    }),
  password: state => {
    state.authMode = "password";
  },
  "logged-out": state => {
    state.authMode = "password";
    state.loggedIn = false;
  },
  "not-set-up": state => {
    firstRun(state);
    state.setup = false;
    state.loggedIn = false;
  },
  "first-run": state => firstRun(state),
  "first-run-no-connection": state => {
    firstRun(state);
    state.webrtcBlocked = true;
  },
  "first-run-connected": state => {
    firstRun(state);
    merge(state, "getCloudState", { connected: true });
    state.values.getTailscaleStatus = state.tailscaleAfterLogin;
  },
  "first-run-https-on": state => {
    firstRun(state);
    merge(state, "getTLSState", { mode: "self-signed" });
  },
  "first-run-certificate": state => certificate(state, { state: "getting" }),
  "first-run-certificate-on": state => certificate(state, { state: "on" }),
  "first-run-certificate-failed": state =>
    certificate(state, {
      state: "failed",
      error: "lookup acme-v02.api.letsencrypt.org: no such host",
    }),
  rebooting: state => {
    state.rebooting = true;
  },
  "fail-safe": state => {
    state.failsafe = { active: true, reason: "video" };
  },
  "no-macros": state => {
    state.values.getKeyboardMacros = [];
  },
  "no-tokens": state => merge(state, "getApiAccess", { tokens: [] }),
  "cloud-no-devices": state => {
    state.cloud.devices = [];
  },
  "no-wake-devices": state => {
    state.values.getWakeOnLanDevices = [];
  },
  "wake-fails": state => {
    state.failures.sendWOLMagicPacket = { code: -32000, message: "Internal error" };
  },
  "extra-ca-saved": state => extraCa(state, ["ROOTAAA"]),
  "extra-ca-two": state => extraCa(state, ["ROOTAAA", "ISSUEBB"]),
  "extra-ca-pending": state => extraCa(state, ["ROOTAAA"], { restartNeeded: true, loaded: 0 }),
  "extra-ca-expiring": state => extraCa(state, ["SOONDDD"]),
  "extra-ca-expired": state => extraCa(state, ["LATEEEE"]),
  "extra-ca-future": state => extraCa(state, ["FUTUREE"]),
  "extra-ca-mixed": state =>
    extraCa(state, ["ROOTAAA", "LEAFCCC", "ROOTAAA"], { unreadable: 1, loaded: 1 }),
  "extra-ca-removed": state => extraCa(state, [], { restartNeeded: true, loaded: 1 }),
  "extra-ca-unusable": state =>
    extraCa(state, [], {
      status: "unusable",
      reason: "no_usable",
      canRemove: true,
      loaded: 0,
    }),
  "extra-ca-special": state =>
    extraCa(state, [], {
      status: "unusable",
      reason: "not_regular",
      canRemove: false,
      loaded: 0,
    }),
  "extra-ca-unreachable": state => {
    state.failures.getExtraCA = { code: -32603, message: "Internal error", data: "device busy" };
  },
  "wireguard-connected": state => wireguard(state),
  "wireguard-connecting": state => {
    wireguard(state);
    state.wireguard.since = Date.now() + 3_600_000;
  },
  "wireguard-no-answer": state => wireguard(state, [{ endpoint: "silent.example.com:51820" }]),
  "wireguard-not-found": state => wireguard(state, [{ endpoint: "missing.example.com:51820" }]),
  "remote-access": state => {
    merge(state, "getCloudState", { connected: true, online: true });
    wireguard(state, undefined, false);
  },
  "remote-access-active": state => {
    merge(state, "getCloudState", { connected: true, online: false });
    merge(state, "getNetbirdStatus", { enabled: true, ...netbirdConnected() });
    wireguard(state);
  },
  "wireguard-off": state => wireguard(state, undefined, false),
  "wireguard-error": state => {
    wireguard(state);
    state.wireguard.error =
      "this device's system has no WireGuard, update the system to the latest version: exit status 1";
  },
  "wireguard-no-password": state => {
    wireguard(state);
    state.authMode = "noPassword";
  },
  "wireguard-peers": state =>
    wireguard(state, [
      { name: "Office", endpoint: "office.example.com:51820" },
      { name: "Home", endpoint: "silent.example.com:51820" },
      { name: "Laptop" },
    ]),
  "vnc-off": state => merge(state, "getVNCState", { vncPassword: true }),
  "vnc-on": state => merge(state, "getVNCState", { enabled: true, vncPassword: true }),
  "vnc-in-use": state =>
    merge(state, "getVNCState", {
      enabled: true,
      vncPassword: true,
      viewers: [
        { address: "192.168.1.20", mode: "h264", encrypted: true },
        { address: "192.168.1.31", mode: "jpeg", encrypted: false },
        { address: "100.64.0.7", mode: "raw", encrypted: false },
      ],
    }),
  "vnc-port-taken": state =>
    merge(state, "getVNCState", {
      enabled: true,
      error: "listen tcp :5900: bind: address already in use",
    }),
  "netbird-login": state =>
    merge(state, "getNetbirdStatus", { enabled: true, state: "needs-login" }),
  "netbird-no-answer": state =>
    merge(state, "getNetbirdStatus", {
      enabled: true,
      hasStoredState: true,
      state: "connecting",
      managementURL: "https://netbird.example.com",
      error: "the server netbird.example.com:443 does not answer",
    }),
  "netbird-waiting": state =>
    merge(state, "getNetbirdStatus", {
      enabled: true,
      state: "needs-login",
      loginURL: "https://login.netbird.io/activate?user_code=WDJB-MJHT",
      loginCode: "WDJB-MJHT",
    }),
  "netbird-connecting": state =>
    merge(state, "getNetbirdStatus", { enabled: true, hasStoredState: true, state: "connecting" }),
  "netbird-reconnecting": state =>
    merge(state, "getNetbirdStatus", {
      enabled: true,
      ...netbirdConnected(),
      state: "connecting",
      error: "the server api.netbird.io:443 does not answer",
    }),
  "netbird-connected": state =>
    merge(state, "getNetbirdStatus", { enabled: true, ...netbirdConnected() }),
  "netbird-custom-server": state =>
    merge(state, "getNetbirdStatus", {
      enabled: true,
      ...netbirdConnected(),
      dnsName: "jetkvm.netbird.example.com",
      managementURL: "https://netbird.example.com",
      loginEndsAt: undefined,
    }),
  "tailscale-login": state => merge(state, "getTailscaleStatus", tailscaleLoggedOut("NeedsLogin")),
  "tailscale-off": state =>
    merge(state, "getTailscaleStatus", {
      enabled: false,
      running: false,
      backendState: "Stopped",
      hasStoredState: true,
    }),
  "tailscale-needs-approval": state =>
    merge(state, "getTailscaleStatus", tailscaleLoggedOut("NeedsMachineAuth")),
  "tailscale-start-error": state =>
    merge(state, "getTailscaleStatus", {
      ...tailscaleLoggedOut("NoState"),
      error: "open /dev/net/tun: no such device",
    }),
  "tailscale-custom-server": state =>
    merge(state, "getTailscaleStatus", {
      ...tailscaleLoggedOut("NeedsLogin"),
      controlURL: "https://headscale.example.com",
    }),
  "tailscale-exit-node": state =>
    merge(state, "getTailscaleStatus", { exitNode: { enabled: true, approved: true } }),
  "tailscale-exit-node-approval": state =>
    merge(state, "getTailscaleStatus", { exitNode: { enabled: true, approved: false } }),
  "tailscale-exit-node-approval-custom": state =>
    merge(state, "getTailscaleStatus", {
      controlURL: "https://headscale.example.com",
      exitNode: { enabled: true, approved: false },
    }),
  "tailscale-exit-node-error": state =>
    merge(state, "getTailscaleStatus", {
      exitNode: {
        enabled: false,
        approved: false,
        error: "modprobe nft_masq: exit status 1",
      },
    }),
  "tailscale-script": state =>
    merge(state, "getTailscaleStatus", { builtin: false, enabled: undefined, exitNode: undefined }),
  "tailscale-script-login": state =>
    merge(state, "getTailscaleStatus", {
      ...tailscaleLoggedOut("NeedsLogin"),
      builtin: false,
      enabled: undefined,
      exitNode: undefined,
    }),
  "display-schedule": state =>
    merge(state, "getDisplaySchedule", {
      dim: { enabled: true, start: "20:00", end: "23:00" },
      off: { enabled: true, start: "22:00", end: "06:00" },
      timezone: "Europe/Berlin",
    }),
  "os-services-install": state => {
    state.capabilities = [...state.capabilities, "removable_storage"];
    merge(state, "getOsServicesSettings", { enabled: true });
    merge(state, "getVideoState", {
      osServices: {
        enabled: true,
        sender: null,
        connected: false,
        video: false,
        videoRegistered: false,
        clipboard: false,
        approvalPending: false,
        fingerprint: "AA:BB:CC:DD:EE:FF:00:11",
      },
    });
  },
  "os-services": state => {
    merge(state, "getOsServicesSettings", {
      enabled: true,
      last_sender_version: "0.4.6",
      last_sender_at: new Date(Date.now() - 120_000).toISOString(),
    });
    merge(state, "getVideoState", {
      osServices: {
        enabled: true,
        sender: { version: "0.4.6", displays: ["1"] },
        connected: true,
        video: false,
        videoRegistered: true,
        clipboard: true,
        approvalPending: false,
        fingerprint: "AA:BB:CC:DD:EE:FF:00:11",
      },
      guestClipboard: { read: true, write: true, primary: false, os: "macos" },
      guestTerminal: true,
      guestFile: { receive: true },
      guestUpdate: { version: "0.4.6", available: false, installable: true, automatic: true },
    });
  },
  "media-off": state => media(state, false),
  "media-ready": state => media(state, true),
  "media-in-use": mediaInUse,
  "media-muted": state => {
    mediaInUse(state);
    merge(state, "getMicrophoneState", { muted: true });
  },
  "media-failed": state => {
    media(state, true);
    merge(state, "getCameraState", { active: false });
    merge(state, "getMicrophoneState", { active: false });
  },
  "speaker-no-room": state =>
    speakerNoRoom(state, [
      [{ device: "mass_storage", enabled: false }],
      [{ device: "camera", enabled: false }],
      [{ device: "microphone", enabled: false }],
    ]),
  "speaker-no-fix": state => speakerNoRoom(state, []),
  "atx-power": state => extension(state, "atx-power"),
  "atx-power-on": state => extension(state, "atx-power", "getATXState", { power: true }),
  "atx-disk-activity": state =>
    extension(state, "atx-power", "getATXState", { power: true, hdd: true }),
  "atx-not-responding": state =>
    extension(state, "atx-power", "getATXState", { responding: false }),
  "atx-no-state": state => {
    extension(state, "atx-power");
    state.failures.getATXState = { code: -32000, message: "Internal error" };
  },
  "dc-power": state => extension(state, "dc-power"),
  "dc-power-on": state =>
    extension(state, "dc-power", "getDCPowerState", {
      isOn: true,
      voltage: 12.1,
      current: 1.6,
      power: 19.4,
      restoreState: 2,
    }),
  "dc-no-restore": state => extension(state, "dc-power", "getDCPowerState", { restoreState: -1 }),
  "serial-console": state => extension(state, "serial-console"),
  "serial-buttons": state =>
    extension(state, "serial-console", "getSerialSettings", {
      hideSerialSettings: true,
      buttons: [
        { id: "b_lab0001", label: "Uptime", command: "uptime", terminator: lf, sort: 0 },
        { id: "b_lab0002", label: "Network", command: "ip -br addr", terminator: lf, sort: 1 },
        { id: "b_lab0003", label: "Kernel log", command: "dmesg | tail", terminator: lf, sort: 2 },
        { id: "b_lab0004", label: "Reboot", command: "reboot", terminator: lf, sort: 3 },
      ],
    }),
  "no-images": state => {
    state.values.listStorageFiles = { files: [] };
    state.values.getStorageSpace = { bytesUsed: 0, bytesFree: 7516192768 };
  },
  "media-mounted-storage": state => {
    state.values.getVirtualMediaState = {
      source: "Storage",
      mode: "CDROM",
      filename: "ubuntu-24.04.1-live-server-amd64.iso",
      url: null,
      path: "/userdata/jetkvm/images/ubuntu-24.04.1-live-server-amd64.iso",
      size: 2773874688,
    };
  },
  "media-mounted-url": state => {
    state.values.getVirtualMediaState = {
      source: "HTTP",
      mode: "CDROM",
      filename: "ubuntu-24.04-desktop-amd64.iso",
      url: "https://images.example.com/ubuntu/ubuntu-24.04-desktop-amd64.iso",
      path: null,
      size: 6114656256,
    };
  },
  "media-mounted-installer": state => {
    state.values.getVirtualMediaState = {
      source: "Builtin",
      mode: "CDROM",
      filename: "Install OS Services.iso",
      url: null,
      path: "/userdata/jetkvm/os-services/Install OS Services.iso",
      size: 18874368,
    };
  },
  "mount-fails": state => {
    state.failures.mountWithStorage = {
      code: -32603,
      message: "Internal error",
      data: "another virtual media is already mounted",
    };
    state.failures.mountWithHTTP = {
      code: -32603,
      message: "Internal error",
      data: "The URL is not available (HTTP 404 Not Found). Check the image URL and try again.",
    };
  },
  "tf-card-ready": state => tfCard(state, {}),
  "tf-card-missing": state => tfCard(state, { cardPresent: false, filesystemMounted: false }),
  "tf-card-unformatted": state => tfCard(state, { filesystemMounted: false }),
  "tf-card-unavailable": state =>
    tfCard(state, { initialized: false, cardPresent: false, filesystemMounted: false }),
  "keyboard-layout-de": state => {
    state.values.getKeyboardLayout = "de-DE";
  },
};

function tfCard(state: DeviceState, storage: Record<string, boolean>) {
  state.capabilities = [...state.capabilities, "removable_storage"];
  state.values.getStorageState = {
    initialized: true,
    cardPresent: true,
    filesystemMounted: true,
    ...storage,
  };
}
