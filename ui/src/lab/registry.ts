import type { ComponentType } from "react";

import { deviceId } from "./device/state";

export type Theme = "light" | "dark";

export interface LabEntry {
  id: string;
  group: string;
  title: string;
  scenario: string;
  url: (theme: Theme) => string;
  state?: unknown;
}

export const caseModules = import.meta.glob<{ default: ComponentType }>("./cases/**/*.lab.tsx");

const slug = (text: string) =>
  text
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");

const acronyms = /\b(lan|kvm)\b/g;

const sentence = (name: string) => {
  const words = name
    .replace(/([a-z0-9])([A-Z])|([A-Z])([A-Z][a-z])/g, "$1$3 $2$4")
    .toLowerCase()
    .replace(acronyms, word => word.toUpperCase());
  return words[0].toUpperCase() + words.slice(1);
};

const caseEntries: LabEntry[] = Object.keys(caseModules).map(path => {
  const id = path.slice("./cases/".length, -".lab.tsx".length);
  const [group, name] = id.split("/");
  return {
    id,
    group: group[0].toUpperCase() + group.slice(1),
    title: sentence(name),
    scenario: "default",
    url: () => `/lab-case#${id}`,
  };
});

const pages =
  (group: string) =>
  (title: string, path: string, scenario = "default", state?: unknown): LabEntry => ({
    id: `${slug(group)}/${slug(title)}`,
    group,
    title,
    scenario,
    url: () => path,
    state,
  });

const page = pages("Pages");
const entry = pages("Login and welcome");
const cloud = pages("Cloud");

const playground = (title: string, path: string): LabEntry => ({
  id: `playgrounds/${slug(title)}`,
  group: "Playgrounds",
  title,
  scenario: "default",
  url: theme => `${path}?theme=${theme}`,
});

const devicePages = [
  page("KVM", "/"),
  page("KVM: USB not attached", "/", "usb-not-attached"),
  page("KVM: OS Services connected", "/", "os-services"),
  page("KVM: Rebooting", "/", "rebooting"),
  page("KVM: Fail safe mode", "/", "fail-safe"),
  page("Other session", "/other-session"),
  page("Settings: General", "/settings/general"),
  page("Settings: Update", "/settings/general/update"),
  page("Settings: Update available", "/settings/general/update", "update-available"),
  page("Settings: Reboot", "/settings/general/reboot"),
  page("Settings: Keyboard and mouse", "/settings/input"),
  page("Settings: Video", "/settings/video"),
  page("Settings: Menu", "/settings"),
  page("Settings: Screen and power", "/settings/hardware"),
  page("Settings: Screen and power with a schedule", "/settings/hardware", "display-schedule"),
  page("Settings: USB", "/settings/usb"),
  page("Settings: Network", "/settings/network"),
  page("Settings: Access", "/settings/access"),
  page("Settings: Create password", "/settings/access/local-auth", "default", {
    init: "createPassword",
  }),
  page("Settings: Change password", "/settings/access/local-auth", "password", {
    init: "updatePassword",
  }),
  page("Settings: Disable password", "/settings/access/local-auth", "password", {
    init: "deletePassword",
  }),
  page("Settings: Tailscale", "/settings/access/tailscale"),
  page("Settings: Tailscale login", "/settings/access/tailscale", "tailscale-login"),
  page("Settings: Tailscale off", "/settings/access/tailscale", "tailscale-off"),
  page(
    "Settings: Tailscale needs approval",
    "/settings/access/tailscale",
    "tailscale-needs-approval",
  ),
  page("Settings: Tailscale start error", "/settings/access/tailscale", "tailscale-start-error"),
  page(
    "Settings: Tailscale custom server",
    "/settings/access/tailscale",
    "tailscale-custom-server",
  ),
  page("Settings: Tailscale exit node", "/settings/access/tailscale", "tailscale-exit-node"),
  page(
    "Settings: Tailscale exit node approval",
    "/settings/access/tailscale",
    "tailscale-exit-node-approval",
  ),
  page(
    "Settings: Tailscale exit node approval, custom server",
    "/settings/access/tailscale",
    "tailscale-exit-node-approval-custom",
  ),
  page(
    "Settings: Tailscale exit node error",
    "/settings/access/tailscale",
    "tailscale-exit-node-error",
  ),
  page("Settings: Tailscale script install", "/settings/access/tailscale", "tailscale-script"),
  page(
    "Settings: Tailscale script install login",
    "/settings/access/tailscale",
    "tailscale-script-login",
  ),
  page("Settings: Remote access", "/settings/access/remote", "remote-access"),
  page("Settings: Remote access new", "/settings/access/remote", "first-run"),
  page("Settings: Remote access active", "/settings/access/remote", "remote-access-active"),
  page("Settings: NetBird", "/settings/access/netbird"),
  page("Settings: NetBird login", "/settings/access/netbird", "netbird-login"),
  page("Settings: NetBird waiting for confirmation", "/settings/access/netbird", "netbird-waiting"),
  page("Settings: NetBird connecting", "/settings/access/netbird", "netbird-connecting"),
  page("Settings: NetBird no answer", "/settings/access/netbird", "netbird-no-answer"),
  page("Settings: NetBird reconnecting", "/settings/access/netbird", "netbird-reconnecting"),
  page("Settings: NetBird connected", "/settings/access/netbird", "netbird-connected"),
  page("Settings: NetBird custom server", "/settings/access/netbird", "netbird-custom-server"),
  page("Settings: VNC", "/settings/access/vnc"),
  page("Settings: VNC off with a password", "/settings/access/vnc", "vnc-off"),
  page("Settings: VNC on", "/settings/access/vnc", "vnc-on"),
  page("Settings: VNC in use", "/settings/access/vnc", "vnc-in-use"),
  page("Settings: VNC port taken", "/settings/access/vnc", "vnc-port-taken"),
  page("Settings: WireGuard", "/settings/access/wireguard"),
  page("Settings: WireGuard connected", "/settings/access/wireguard", "wireguard-connected"),
  page("Settings: WireGuard connecting", "/settings/access/wireguard", "wireguard-connecting"),
  page("Settings: WireGuard no answer", "/settings/access/wireguard", "wireguard-no-answer"),
  page("Settings: WireGuard not found", "/settings/access/wireguard", "wireguard-not-found"),
  page("Settings: WireGuard off", "/settings/access/wireguard", "wireguard-off"),
  page("Settings: WireGuard tunnel error", "/settings/access/wireguard", "wireguard-error"),
  page(
    "Settings: WireGuard without a password",
    "/settings/access/wireguard",
    "wireguard-no-password",
  ),
  page("Settings: WireGuard with three peers", "/settings/access/wireguard", "wireguard-peers"),
  page("Settings: Agents", "/settings/access/agents"),
  page("Settings: Agents empty", "/settings/access/agents", "no-tokens"),
  page("Settings: Cloud", "/settings/access/cloud"),
  page("Settings: Cloud, extra CA saved", "/settings/access/cloud", "extra-ca-saved"),
  page(
    "Settings: Cloud, extra CA saved and not active",
    "/settings/access/cloud",
    "extra-ca-pending",
  ),
  page("Settings: Cloud, two extra CAs", "/settings/access/cloud", "extra-ca-two"),
  page("Settings: Cloud, extra CA expiring", "/settings/access/cloud", "extra-ca-expiring"),
  page("Settings: Cloud, extra CA expired", "/settings/access/cloud", "extra-ca-expired"),
  page("Settings: Cloud, extra CA not valid yet", "/settings/access/cloud", "extra-ca-future"),
  page(
    "Settings: Cloud, extra CA file with skipped entries",
    "/settings/access/cloud",
    "extra-ca-mixed",
  ),
  page(
    "Settings: Cloud, extra CA removed, reboot pending",
    "/settings/access/cloud",
    "extra-ca-removed",
  ),
  page("Settings: Cloud, extra CA file not used", "/settings/access/cloud", "extra-ca-unusable"),
  page(
    "Settings: Cloud, extra CA path is not a file",
    "/settings/access/cloud",
    "extra-ca-special",
  ),
  page("Settings: Cloud, extra CA load fails", "/settings/access/cloud", "extra-ca-unreachable"),
  page("Settings: MQTT", "/settings/mqtt"),
  page("Settings: OS Services", "/settings/os-services"),
  page("Settings: OS Services install", "/settings/os-services", "os-services-install"),
  page("Settings: OS Services connected", "/settings/os-services", "os-services"),
  page("Settings: Appearance", "/settings/appearance"),
  page("Settings: Macros", "/settings/macros"),
  page("Settings: Macros empty", "/settings/macros", "no-macros"),
  page("Settings: Add macro", "/settings/macros/add"),
  page("Settings: Developer", "/settings/developer"),
  entry("Login", "/login-local", "logged-out"),
  entry("Welcome", "/welcome", "not-set-up"),
  entry("Welcome: Password", "/welcome/password", "not-set-up"),
  entry("Welcome: Name", "/welcome/name", "first-run"),
  entry("Welcome: Remote access", "/welcome/remote", "first-run"),
  entry("Welcome: No connection", "/welcome/remote", "first-run-no-connection"),
  entry("Welcome: Remote access connected", "/welcome/remote", "first-run-connected"),
  entry("Welcome: HTTPS", "/welcome/https", "first-run"),
  entry("Welcome: HTTPS with Tailscale", "/welcome/https", "first-run-connected"),
  entry("Welcome: HTTPS is on", "/welcome/https", "first-run-https-on"),
  entry("Welcome: Trusted HTTPS is on", "/welcome/certificate", "first-run-certificate-on"),
  entry("Welcome: Certificate", "/welcome/certificate", "first-run-certificate"),
  entry("Welcome: Certificate failed", "/welcome/certificate", "first-run-certificate-failed"),
  entry("Welcome: Update", "/welcome/update", "first-run"),
  cloud("Log in", "/login"),
  cloud("Sign up", "/signup"),
  cloud("Adopt: log in", `/login?deviceId=${deviceId}`),
  cloud("Adopt: sign up", `/signup?deviceId=${deviceId}`),
  cloud("Adopt: name the device", `/devices/${deviceId}/setup`),
  cloud("Adopt: already adopted", "/devices/already-adopted"),
  cloud("Devices", "/devices"),
  cloud("Devices: none", "/devices", "cloud-no-devices"),
  cloud("Rename device", `/devices/${deviceId}/rename`),
  cloud("Deregister device", `/devices/${deviceId}/deregister`),
];

const playgrounds = [
  playground("Connection diagnosis", "/playground"),
  playground("Agent access", "/playground/agent"),
  playground("Audio and camera", "/playground/media"),
  playground("Tailscale HTTPS", "/playground/https"),
];

const groupOrder = [
  "Primitives",
  "Components",
  "Popovers",
  "Pages",
  "Login and welcome",
  "Cloud",
  "Playgrounds",
];
const rank = (group: string) => {
  const index = groupOrder.indexOf(group);
  return index < 0 ? groupOrder.length : index;
};

export const entries: LabEntry[] = [...caseEntries, ...devicePages, ...playgrounds].sort(
  (a, b) => rank(a.group) - rank(b.group),
);

export const groups = [...new Set(entries.map(entry => entry.group))];
