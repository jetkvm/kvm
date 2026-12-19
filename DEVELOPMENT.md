# JetKVM Development Guide

<div align="center" width="100%">
<img src="https://jetkvm.com/logo-blue.png" align="center" height="28px">

[Discord](https://jetkvm.com/discord) | [Website](https://jetkvm.com) | [Issues](https://github.com/jetkvm/cloud-api/issues) | [Docs](https://jetkvm.com/docs)
[![Twitter](https://img.shields.io/twitter/url/https/twitter.com/jetkvm.svg?style=social&label=Follow%20%40JetKVM)](https://twitter.com/jetkvm)
[![Go Report Card](https://goreportcard.com/badge/github.com/jetkvm/kvm)](https://goreportcard.com/report/github.com/jetkvm/kvm)

</div>

Welcome to JetKVM development! This guide will help you get started quickly, whether you're fixing bugs, adding features, or just exploring the codebase.

## Get Started

### Prerequisites

- **A JetKVM device** (for full development)
- **[Go 1.26.6+](https://go.dev/doc/install)** and **[Node.js 22.21.1](https://nodejs.org/en/download/)**
- **[Git](https://git-scm.com/downloads)** for version control
- **[SSH access](https://jetkvm.com/docs/advanced-usage/developing#developer-mode)** to your JetKVM device

### Development Environment

**Recommended:** Development is best done on **Linux** or **macOS**.

If you're using Windows, we strongly recommend using **WSL (Windows Subsystem for Linux)** for the best development experience:

- [Install WSL on Windows](https://docs.microsoft.com/en-us/windows/wsl/install)
- [WSL Setup Guide](https://docs.microsoft.com/en-us/windows/wsl/setup/environment)

This ensures compatibility with shell scripts and build tools used in the project.

### Project Setup

1. **Clone the repository:**

   ```bash
   git clone https://github.com/jetkvm/kvm.git
   cd kvm
   ```

2. **Check your tools:**

   ```bash
   go version && node --version
   ```

3. **Find your JetKVM IP address** (check your router or device screen)

4. **Deploy and test:**

   ```bash
   ./dev_deploy.sh -r 192.168.1.100  # Replace with your device IP
   ```

5. **Open in browser:** `http://192.168.1.100`

That's it! You're now running your own development version of JetKVM.

---

## Common Tasks

### Modify the UI

```bash
cd ui
npm install
./dev_device.sh 192.168.1.100  # Replace with your device IP
```

Now edit files in `ui/src/` and see changes live in your browser!

### Modify the backend

```bash
# Edit Go files (config.go, web.go, etc.)
./dev_deploy.sh -r 192.168.1.100 --skip-ui-build
```

### Run tests

```bash
./dev_deploy.sh -r 192.168.1.100 --run-go-tests
```

### View logs

```bash
ssh root@192.168.1.100
tail -f /userdata/jetkvm/last.log
```

---

## Project Layout

```plaintext
/kvm/
├── main.go                   # App entry point
├── config.go                 # Settings & configuration
├── display.go                # Device UI control
├── web.go                    # API endpoints
├── cmd/                      # Command line main
├── internal/                 # Internal Go packages
│   ├── confparser/           # Configuration file implementation
│   ├── hidrpc/               # HIDRPC implementation for HID devices (keyboard, mouse, etc.)
│   ├── keyboard/             # Keyboard layouts (layouts/*.json) and macro key codes
│   ├── logging/              # Logging implementation
│   ├── mdns/                 # mDNS implementation
│   ├── native/               # CGO / Native code glue layer (on-device hardware)
│   │   ├── cgo/              # C files for the native library (HDMI, Touchscreen, etc.)
│   │   └── eez/              # EEZ Studio Project files (for Touchscreen)
│   ├── network/              # Network implementation
│   ├── sync/                 # Synchronization primatives with automatic logging (if synctrace enabled)
│   ├── timesync/             # Time sync/NTP implementation
│   ├── tzdata/               # Timezone data and generation
│   ├── udhcpc/               # DHCP implementation
│   ├── usbgadget/            # USB gadget
│   ├── utils/                # SSH handling
│   └── websecure/            # TLS certificate management
├── pkg/                      # External packages that have customizations
│   ├── myip/                 # Get public IP information
│   └── nmlite/               # Network link manager
├── resource/                 # Script that runs the Go tests on the device
├── scripts/                  # Bash shell scripts for building and deploying
└── static/                   #  (react client build output)
└── ui/                       # React frontend
    ├── localization/         # Client UI localization (i18n)
    │   ├── jetKVM.UI.inlang/ # Settings for inlang
    │   └── messages/         # Messages localized
    ├── public/               # UI website static images and fonts
    └── src/                  # Client React UI
        ├── assets/           # UI in-page images
        ├── components/       # UI components
        ├── hooks/            # Hooks (stores, RPC handling, virtual devices)
        ├── paraglide/        #  (localization compiled messages output)
        ├── providers/        # Feature flags
        └── routes/           # Pages (login, settings, etc.)
```

**Key files for beginners:**

- `web.go` - Add new API endpoints here
- `config.go` - Add new settings here
- `tailscale.go` - Built-in Tailscale client lifecycle and RPC methods
- `netbird.go` - Built-in NetBird client lifecycle and RPC methods (the client itself is in `internal/netbird`)
- `wireguard.go` - WireGuard settings and status (the tunnel itself is in `internal/wireguard`)
- `ui/src/routes/` - Add new pages here
- `ui/src/components/` - Add new UI components here

---

## Development Modes

### Full Development (Recommended)

#### _Best for: Complete feature development_

```bash
# Deploy everything to your JetKVM device
./dev_deploy.sh -r <YOUR_DEVICE_IP>
```

### Frontend Only

#### _Best for: UI changes without device_

```bash
cd ui
npm ci
./dev_device.sh <YOUR_DEVICE_IP>
```

### Touchscreen Changes

Please click the `Build` button in EEZ Studio then run `./dev_deploy.sh -r <YOUR_DEVICE_IP> --skip-ui-build` to deploy the changes to your device. Initial build might take more than 10 minutes as it will also need to fetch and build LVGL and other dependencies.

### Quick Backend Changes

#### _Best for: API or backend logic changes_

```bash
# Skip frontend build for faster deployment
./dev_deploy.sh -r <YOUR_DEVICE_IP> --skip-ui-build
```

---

## Debugging Made Easy

### Check if everything is working

```bash
# Test connection to device
ping 192.168.1.100

# Check if JetKVM is running
ssh root@192.168.1.100 ps aux | grep jetkvm
```

### View live logs

The file `/userdata/jetkvm/last.log` contains the JetKVM logs. You can view live logs with:

```bash
ssh root@192.168.1.100
tail -f /userdata/jetkvm/last.log
```

### Reset everything (if stuck)

```bash
ssh root@192.168.1.100
rm /userdata/kvm_config.json
systemctl restart jetkvm
```

### Debug native code with gdbserver

Change the `TARGET_IP` in `.vscode/settings.json` to your JetKVM device IP, then set breakpoints in your native code and start the `Debug Native` configuration in VSCode.

The code and GDB server will be deployed automatically.

---

## Testing Your Changes

### Manual Testing

1. Deploy your changes: `./dev_deploy.sh -r <IP>`
2. Open browser: `http://<IP>`
3. Test your feature
4. Check logs: `ssh root@<IP> tail -f /userdata/jetkvm/last.log`

### Automated Testing

```bash
# Run all tests
./dev_deploy.sh -r <IP> --run-go-tests

# Frontend checks, the same three that CI runs
cd ui && npm run format:check && npm run lint && npm run typecheck
```

### API Testing

```bash
# Test login endpoint
curl -X POST http://<IP>/auth/password-local \
  -H "Content-Type: application/json" \
  -d '{"password": "test123"}'
```

### Tailscale

JetKVM embeds the Tailscale client (`tsnet`) in the app process. `internal/tailscale` creates the `tailscale0` TUN device, starts the client with its state in `/userdata/jetkvm/tailscale`, and gives the interface the addresses that the control server assigns. The web UI, WebRTC and SSH are then reachable on the tailnet address without other changes.

JSON-RPC methods:

- `getTailscaleStatus` returns the state, the login URL, the tailnet addresses and the effective `controlURL`
- `setTailscaleEnabled` starts or stops the built-in client and persists the choice
- `loginTailscale` joins with an auth key; an empty key requests a new login URL
- `logoutTailscale` removes the device from the tailnet
- `setTailscaleControlURL` updates and persists the URL (empty value resets to default)
- `setTailscaleExitNode` offers or withdraws the JetKVM as an exit node and persists the choice

The device sends a `tailscaleStatus` event on each state change.

Notes:

- Control server URLs must be `http://` or `https://` and include a host. Query strings, fragments, user info, and non-root paths are rejected.
- A control server change logs the built-in client out of the previous server.
- A Tailscale installed with the install script (`/userdata/tailscale`) keeps working. The built-in client cannot be enabled while that installation exists; its control server changes are applied with `tailscale set --login-server=...`.
- Log upload to Tailscale is off (`TS_NO_LOGS_NO_SUPPORT`).

Exit node:

- `tsnet` resets its preferences at each start, so the app sets the two default routes (`0.0.0.0/0` and `::/0`) after each start when `tailscale_exit_node` is set in the config.
- With a kernel TUN device, `tsnet` gives exit node traffic to the kernel. `internal/tailscale/forward.go` loads the nftables modules, adds the table `inet jetkvm-exit-node` and turns on IPv4 and IPv6 forwarding. The forward chain drops all traffic that does not enter through `tailscale0` or answer it, and the postrouting chain masquerades traffic from `tailscale0`. The table and the forwarding setting are removed when the exit node or the client is turned off.
- `getTailscaleStatus` has `exitNode` (`enabled`, `approved`, `error`) only for the built-in client while the tunnel interface exists. `approved` is true when the control server allows the routes. A tailnet admin approves the exit node in the admin console; on Headscale, use `headscale nodes approve-routes`.
- Tailscale does not let exit node clients reach the local network of the JetKVM.
- On Linux with the `wireguard` kernel module, `internal/tailscale/kernel_wg_linux.go` backs `tailscale0` with kernel `wireguard.ko` (NEON ChaCha20 / ARM Poly1305) while keeping Tailscale's `magicsock` control plane, STUN, Disco, and DERP fallback (via a per-peer loopback UDP bridge). A stateless `nftables` raw table (`inet jetkvm-wg-mux`) steers WireGuard UDP packets (types 1–4) between port `41641` and kernel WireGuard's port while leaving Disco/STUN on `41641`. `fq_codel` and elevated app thread priority keep 1080p60 video and HID responsive alongside ~25–27 Mbit/s exit-node traffic (~44–47 Mbit/s standalone). If `wireguard.ko` is unavailable (or `JETKVM_TAILSCALE_USERSPACE=1` is set), it falls back to a userspace TUN device via `tsnet`.
- `TestForwardingServesOnlyTheTunnel` needs root. It runs in its own network namespace: `go test -c -o tailscale.test ./internal/tailscale/ && sudo ./tailscale.test -test.v -test.run TestForwarding`.

To test the join flow on a device, give the Playwright runner an auth key. The runner must be a member of the same tailnet:

```sh
JETKVM_URL=http://device-under-test \
TAILSCALE_AUTHKEY=tskey-auth-... \
TAILSCALE_CONTROL_URL=https://headscale.example.com \
./node_modules/.bin/playwright test --project=ui tailscale.spec.ts
```

`TAILSCALE_CONTROL_URL` is optional. Without `TAILSCALE_AUTHKEY`, only the enable and login-link test runs.

### NetBird

JetKVM embeds the NetBird client (`github.com/netbirdio/netbird/client/embed`) in the app process. `internal/netbird` keeps its state in `/userdata/jetkvm/netbird` and runs the tunnel on a kernel WireGuard interface (`wt0`).

JSON-RPC methods:

- `getNetbirdStatus` returns the state (`stopped`, `connecting`, `needs-login` or `connected`), the login URL, the addresses, the DNS name, the end of the login and the effective `managementURL`
- `setNetbirdEnabled` starts or stops the client and persists the choice
- `loginNetbird` joins with a setup key; an empty key requests a browser login URL
- `logoutNetbird` removes the device from the NetBird network
- `setNetbirdManagementURL` updates and persists the server URL (empty value resets to NetBird Cloud) and logs out of the previous server

The device sends a `netbirdStatus` event on each state change.

Notes:

- A browser login expires after the time that the NetBird account sets (24 hours by default). The device then shows `needs-login`. A device that joined with a setup key has no such limit.
- The access rules of the NetBird account apply on the device through nftables. The system image has no `modules.alias`, so the kernel does not load the nftables modules on demand; `internal/netbird` loads the ones that the client needs.
- The client does not change the DNS settings of the device, does not route traffic for other devices, and does not use the network routes or exit nodes of the account. The NetBird SSH server, VNC server, remote jobs and metrics upload are off.
- NetBird and Tailscale can run at the same time. Both use addresses from `100.64.0.0/10`. The NetBird network is a `/16` in that range and its route is the more specific one, so a Tailscale device with an address in the same `/16` cannot reach the JetKVM over Tailscale while NetBird is on.
- NetBird sets the name of a device when the device joins. A later hostname change on the JetKVM does not rename it.
- `go.mod` replaces NetBird with [jetkvm/netbird](https://github.com/jetkvm/netbird/tree/v0.85.1-jetkvm), which is v0.85.1 with [netbirdio/netbird#8945](https://github.com/netbirdio/netbird/pull/8945). Without that change, NetBird does not compile with the version of `pion/stun` that the app uses. Remove the `replace` when a NetBird release contains it.

To test the join flow on a device, give the Playwright runner a setup key. The runner must be a peer in the same network:

```sh
JETKVM_URL=http://device-under-test \
NETBIRD_SETUP_KEY=... \
NETBIRD_MANAGEMENT_URL=https://netbird.example.com \
./node_modules/.bin/playwright test --project=ui netbird.spec.ts
```

`NETBIRD_MANAGEMENT_URL` is optional. Without `NETBIRD_SETUP_KEY`, only the enable and login-link test runs.

### WireGuard testing

JetKVM can run a kernel WireGuard interface (`wg0`) so the device can be reached over a self-hosted VPN. The settings are stored under `wireguard_config` in `/userdata/kvm_config.json` and exposed through JSON-RPC:

- `getWireguardSettings` returns the settings with the private and preshared keys masked
- `setWireguardSettings` validates and applies the settings, and saves them only when the tunnel could be set up; after a failure the previous tunnel is restored
- `generateWireguardKey` replaces the device's private key in the same way and returns the public key
- `getWireguardStatus` returns the interface state, public key and per-peer handshake and traffic, an endpoint name that does not resolve (`unresolvedHost`) and a peer that does not answer (`unanswered`)
- `parseWireguardConfig` parses a `.conf` (wg-quick format) without saving it; options that the device does not use (`DNS`, `Table`, `PostUp` and the like) are skipped

Notes:

- The kernel needs the WireGuard module (`CONFIG_WIREGUARD`). Without it, turning WireGuard on fails with an error that says so.
- The allowed IPs of a peer say which addresses can reach the device through that peer. `0.0.0.0/0` and `::/0` are accepted, so a normal client config file works as it is. They do not send the device's own traffic through the VPN: the routes are in a table that only traffic from the tunnel addresses uses.
- The device only answers connections that come in through the tunnel; it cannot start a connection to an address in the VPN. The tunnel addresses are set as `/32` or `/128` and the allowed IPs are routed in table `19019`, which an `ip rule` uses for traffic from the tunnel addresses only. The rules and routes are marked with protocol `245`, and the interface with the alias `jetkvm-wireguard`; only marked ones are ever removed, so a WireGuard interface set up by hand is left alone unless WireGuard is turned on in the UI, which takes it over. The main routing table is not changed, so replies to clients that reach the device over the LAN keep going out over the LAN.
- The MTU of `wg0` is `1420` unless the settings give another value from `1280` to `1500`.
- An imported peer with an endpoint and no keepalive gets a keepalive of 25 seconds. The device sends nothing into the tunnel by itself, so without a keepalive it never starts the handshake, and a router in front of it closes the path that the server answers on. A client config from UniFi has no keepalive line, and one from wg-easy has `PersistentKeepalive = 0`.
- An endpoint without a port uses `51820`. Host name endpoints of peers with a keepalive are resolved again while the peer has no recent handshake.
- The private and preshared keys are masked in `getWireguardSettings` and in the diagnostics download.
- Check the tunnel on the device with `ip addr show wg0`, `ip rule` and `ip route show table all | grep wg0` (BusyBox `ip` does not take a table number this large).

Tests:

- `internal/wireguard/manager_linux_test.go` sets up real interfaces, rules and routes and sends traffic through a tunnel between two network namespaces. It needs root and skips without it: `go test -c -o /tmp/wireguard.test ./internal/wireguard/ && sudo /tmp/wireguard.test -test.v`. The test binary moves itself into a private network namespace, so the machine's own network is not changed.
- `ui/e2e/wireguard.spec.ts` sets the tunnel up on the settings page of a real device and loads the web UI through it. Its peer is `e2e/wireguard-peer`, a userspace WireGuard that needs no root; the test builds it with `go build`. The device must reach the machine that runs the test over UDP.


### End to End Testing

The UI has been set up with some end-to-end tests to ensure basic functionality. It's ideal that as you add featured, you add new tests and update existing ones. At minimum, ensure that existing end-to-end tests continue to pass.

#### Setup

The end-to-end tests require a connection to GitHub and the GitHub GH CLI to be installed and authorized. See [installation instructions](https://github.com/cli/cli?tab=readme-ov-file#installation). After confirming the GH install works, authorize the CLI using

```bash
gh auth login
```

#### Running the tests

Before starting a pull-request (PR) on GitHub, make sure that the system still passes all end-to-end tests. Use the following command after ensuring the setup above has been completed. The test will do a complete native, UI build, and device service. It will then ask for the IP of your test device. **Warning**, this will deploy your changes to the specified JetKVM device, so recovery may be required if something severe breaks. It may also **reset the configuration** of the test device, so be prepared to re-adopt and configure when done. You will need to ensure the KVM is connected to an HDMI and USB port of an actual machine that is on and active so that keyboard status, mouse movement, and display capture are testable.

```bash
make test_e2e DEVICE_IP=<IP>
```

#### Selecting and restoring hardware tests

The existing Playwright runner accepts `JETKVM_URL`, `JETKVM_REMOTE_HOST` and
`JETKVM_DEVICE_SSH=0` for devices without a shell. From `ui/`:

```sh
JETKVM_URL=http://device-under-test \
JETKVM_REMOTE_HOST=testuser@target-host \
JETKVM_DEVICE_SSH=0 \
./node_modules/.bin/playwright test --no-deps --grep-invert '@ssh|@serial'
```

`--no-deps` prevents excluded dependency projects from being added back to the
selection. Choose exclusions for the available equipment and capabilities.
H.265-specific assertions use `@h265`, custom EDID uses `@custom-edid`, and
Prometheus-dependent time-sync assertions use `@metrics`. Shared codec checks
exercise the codecs reported by the device.

Host suites require no-password access. If the device is protected, disable
protection before running them; host-suite setup no longer deletes configuration
through SSH. Browser authentication helpers accept `JETKVM_PASSWORD` for an
existing password and report unavailable shell recovery explicitly.

Shared host fixtures capture USB identity/classes, emulation, audio, mounted
media and keyboard macros, configure the test devices, then restore the captured
state. Cleanup attempts independent settings even if one restoration fails and
reports those failures. Use one browser/test owner at a time.

Without device SSH, upload verification reads the explicitly identified USB
block device through the connected host's Go agent and checks its SHA-256.
The agent runs with noninteractive sudo on a dedicated test host; its HTTP API
must only be reachable by trusted test runners. PipeWire commands run as the
original sudo user so desktop audio continues to work. Ambiguous devices and
short reads fail instead of accepting an incomplete image.

Static checks:

```sh
# From ui/. Both cover src, e2e and tests.
npm run typecheck
npm run lint
# From the repository root
(cd e2e/remote-agent && go test -race ./...)
```

Welcome and factory-reset tests use the public reset RPC and setup API, and
carry `@destructive`. Run them on a disposable, DHCP-addressable test device:
reset erases uploaded files and uncaptured settings. A mounted stored image is
rejected before resetting because its bytes cannot be restored. Captured USB,
network, display, macros and supported access/developer settings are restored.
These tests do not preserve cloud credentials or arbitrary uploaded data.

The login rate-limit test retains an authenticated cleanup session while a
separate browser context submits incorrect passwords. Cleanup disables the test
password through that retained session and reboots through RPC to clear the
in-memory limiter. It does not wait for or shorten the production lockout.

The custom-NTP case starts a temporary responder through the host agent and
checks that the device queries it before and after reboot. The host name must
resolve from the device, or use its IPv4 address, and UDP port 123 must be free.
The responder accepts requests only from the configured device IP and stops
when its owning HTTP request closes, with a seven-minute maximum lifetime.
Public fallback is disabled during this case, and original network settings
are restored in cleanup. No device SSH or Prometheus metrics are required.

---

## Common Issues & Solutions

### "Build failed" or "Permission denied"

```bash
# Fix permissions
ssh root@<IP> chmod +x /userdata/jetkvm/bin/jetkvm_app_debug

# Clean and rebuild
go clean -modcache
go mod tidy
make build_dev
```

### "Can't connect to device"

```bash
# Check network
ping <IP>

# Check SSH
ssh root@<IP> echo "Connection OK"
```

### "Frontend not updating"

```bash
# Clear cache and rebuild
cd ui
npm cache clean --force
rm -rf node_modules
npm install
```

### "Device UI Fails to Build"

If while trying to build you run into an error message similar to :

```plaintext
In file included from /workspaces/kvm/internal/native/cgo/ctrl.c:15:
/workspaces/kvm/internal/native/cgo/ui_index.h:4:10: fatal error: ui/ui.h: No such file or directory
 #include "ui/ui.h"
          ^~~~~~~~~
compilation terminated.
```

This means that your system didn't create the directory-link to from _./internal/native/cgo/ui_ to ./internal/native/eez/src/ui when the repository was checked out. You can verify this is the case if _./internal/native/cgo/ui_ appears as a plain text file with only the textual contents:

```plaintext
../eez/src/ui
```

If this happens to you need to [enable git creation of symbolic links](https://stackoverflow.com/a/59761201/2076) either globally or for the KVM repository:

```bash
   # Globally enable git to create symlinks
   git config --global core.symlinks true
   git restore internal/native/cgo/ui
```

```bash
   # Enable git to create symlinks only in this project
   git config core.symlinks true
   git restore internal/native/cgo/ui
```

Or if you want to manually create the symlink use:

```bash
   # linux
   cd internal/native/cgo
   rm ui
   ln -s ../eez/src/ui ui
```

```batch
   rem Windows
   cd internal/native/cgo
   del ui
   mklink /d ui ..\eez\src\ui
```

### Build is unstable even before you changed anything

Make sure you clean up your _node_ modules and do an `npm ci` (**not** `npm i`) to ensure that you get the exact packages required by _package-lock.json_. This is especially important when switching branches!

```bash
cd ui && rm -rf node_modules/ && npm ci && cd ..
```

If you are working on upgrades to the UI packages use this command to wipe the slate clean and get a new valid _package-lock.json_:

```bash
cd ui && rm -rf node_modules/ package-lock.json && npm i && cd ..
```

### Device panics or becomes unresponsive

You can also run the device-side _go_ code under a debug session to view the logs as the device is booting up and being used. To do this use the following command in your development command-line (where the IP is the JetKVM device's IP on your network) to see a very detailed `synctrace` of all mutex activity:

```bash
./dev_deploy.sh -r <IP> --enable-sync-trace
```

---

## Next Steps

### Adding a New Feature

1. **Backend:** Add API endpoint in `web.go`
2. **Config:** Add settings in `config.go`
3. **Frontend:** Add UI in `ui/src/routes/`
4. **Test:** Deploy and test with `./dev_deploy.sh`

### Code Style

- **Go:** Follow standard Go conventions
- **TypeScript:** Use TypeScript for type safety
- **React:** Keep components small and reusable
- **Localization:** Ensure all user-facing strings in the frontend are [localized](#localization)

### Environment Variables

```bash
# Enable debug logging
export LOG_TRACE_SCOPES="jetkvm,cloud,websocket,native,jsonrpc"

# Frontend development
export JETKVM_PROXY_URL="ws://<IP>"
```

---

## Need Help?

1. **Check logs first:** `ssh root@<IP> tail -f /userdata/jetkvm/last.log`
2. **Search issues:** [GitHub Issues](https://github.com/jetkvm/kvm/issues)
3. **Ask on Discord:** [JetKVM Discord](https://jetkvm.com/discord)
4. **Read docs:** [JetKVM Documentation](https://jetkvm.com/docs)

---

## Contributing

### Ready to contribute?

1. Fork the repository
2. Create a feature branch
3. Make your changes
4. Test thoroughly
5. Submit a pull request

### Before submitting

- [ ] Code works on device
- [ ] Tests pass
- [ ] Code follows style guidelines
- [ ] Frontend user-facing strings [localized](#localization)
- [ ] Documentation updated (if needed)

---

## Advanced Topics

### Performance Profiling

1. Enable `Developer Mode` on your JetKVM device
2. Add a password on the `Access` tab

```bash
# Access profiling
curl http://api:$JETKVM_PASSWORD@YOUR_DEVICE_IP/developer/pprof/
```

### Advanced Environment Variables

```bash
# Enable trace logging (useful for debugging)
export LOG_TRACE_SCOPES="jetkvm,cloud,websocket,native,jsonrpc"

# For frontend development
export JETKVM_PROXY_URL="ws://<JETKVM_IP>"

# Enable SSL in development
export USE_SSL=true
```

### Configuration Management

The application uses a JSON configuration file stored at `/userdata/kvm_config.json`.

#### Adding New Configuration Options

1. **Update the Config struct in `config.go`:**

   ```go
   type Config struct {
       // ... existing fields
       NewFeatureEnabled bool `json:"new_feature_enabled"`
   }
   ```

2. **Update the default configuration:**

   ```go
   var defaultConfig = &Config{
       // ... existing defaults
       NewFeatureEnabled: false,
   }
   ```

3. **Add migration logic if needed for existing installations**

### LVGL Build

We modified the LVGL code a little bit to remove unused fonts and examples.
The patches are generated by

```bash
git diff --cached --diff-filter=d > ../internal/native/cgo/lvgl-minify.patch && \
git diff --name-only --diff-filter=D --cached > ../internal/native/cgo/lvgl-minify.del
```

### Localization

The browser/client frontend uses the [paraglide-js](https://inlang.com/m/gerre34r/library-inlang-paraglideJs) plug-in from the [inlang.com](https://inlang.com/) project to allow compile-time validated localization of all user-facing UI strings in the browser/client UI. This includes `title`, `text`, `name`, `description`, `placeholder`, `label`, `aria-label`, _message attributes_ (such as `confirmText`, `unit`, `badge`, `tag`, or `flag`), HTML _element text_ (such as `<h?>`, `<span>`, or `<p>` elements), _notifications messages_, and option _label_ strings, etc.

We **do not** translate the console log messages, CSS class names, theme names, nor the various _value_ strings (e.g. for value/label pair options), nor URL routes.

The localizations are stored in _.json_ files in the `ui/localizations/messages` directory, with one language-per-file using the [ISO 3166-1 alpha-2 country code](https://en.wikipedia.org/wiki/ISO_3166-1_alpha-2) (e.g. en for English, de for German, etc.)

#### m-function-matcher

The translations are extracted into language files (e.g. _en.json_ for English) and then paraglide-js compiles them into helpers for use with the [m-function-matcher](https://inlang.com/m/632iow21/plugin-inlang-mFunctionMatcher). An example:

```tsx
<SettingsPageHeader
  title={m.extensions_atx_power_control()}
  description={m.extensions_atx_power_control_description()}
/>
```

#### shakespere plug-in

If you enable the [Sherlock](https://inlang.com/m/r7kp499g/app-inlang-ideExtension) plug-in, the localized text "tooltip" is shown in the VSCode editor after any localized text in the language you've selected for preview. In this image, it's the blue text at the end of the line :

![Showing the translation preview](https://github.com/user-attachments/assets/f6d6dae6-919f-4319-b7bf-500cb1fd458d)

#### Process

##### Localizing a UI

1. Locate a string that is visible to the end user on the client/browser
2. Assign that string a "key" that reflects the logical meaning of the string in snake-case (look at existing localizations for examples), for example if there's a string `This is a test` on the _thing edit page_ it would be "thing_edit_this_is_a_test"

   ```json
   "thing_edit_this_is_a_test": "This is a test",
   ```

3. Add the key and string to the _ui/localization/messages/en.json_ like this:

   - **Note** if the string has replacement parameters (line a user-entered name), the syntax for the localized string has `{ }` around the replacement token (e.g. _This is your name: {name}_). An complex example:

   ```react
   {m.mount_button_showing_results({
      from: indexOfFirstFile + 1,
      to: Math.min(indexOfLastFile, onStorageFiles.length),
      total: onStorageFiles.length
   })}
   ```

4. Save the _en.json_ file and execute `npm run i18n:resort` to resort the language files, `npm run i18n:validate` to validate the translations, and `npm run i18n:compile` to create the m-functions (you can use `npm run i18n` to do all three steps in order)
5. Edit the _.tsx_ file and replace the string with the calls to the new m-function which will be the key-string you chose in snake-case. For example `This is a test` in _thing edit page_ turns into `m.thing_edit_this_is_a_test()`
   - **Note** if the string has a replacement token, supply that to the m-function, for example for the literal `I will call you {name}`, use `m.profile_i_will_call_you({ name: edit.value })`
6. When all your strings are extracted, run `npm run i18n:machine-translate` to get a first-stab at the translations for the other supported languages. Make sure you use an LLM (you can use [aifiesta](https://chat.aifiesta.ai/chat/) to use multiple LLMs) or a [translator](https://translate.google.com) of some form to back-translate each **new** machine-generation in each _language_ to ensure those terms translate reasonably.

### Adding a new language

1. Get the [ISO 3166-1 alpha-2 country code](https://en.wikipedia.org/wiki/ISO_3166-1_alpha-2) (for example AT for Austria)
2. Create a **new empty** file in the _ui/localization/messages_ directory (example _at.json_)
3. Add the new country code to the _ui/localization/jetKVM.UI.inlang/settings.json_ file in both the `"locales"` and the `"languageTags"` section (inlang and Sherlock aren't exactly current to each other, so we need it in both places). That file also declares the `baseLocale/sourceLanguageTag` which is `"en"` because this project started out in English. **Do NOT change that**.
4. Add the locale name of the language to **all** the _ui/localization/messages/_ files (example `"locale_at.json": "Österreichisches Deutsch",`)
   - In the _en.json_ file, use the name of the language **in that  language**. For example `"locale_es": "Español"`.
   - In all other translation files, use the name of the language **in the language of the containing file** (example, in _local_da.json_ (Danish), we have `"locale_de": "Tysk",` for German).
5. Run `npm run i18n:machine-translate` to do an initial pass at localizing all other existing messages to the new language then correct anything that looks incorrect. We're aiming for translations that make sense to the native speakers of the target language.
   - **Note** you will get an error _DB has been closed_, ignore that message, we're not using a database.
   - **Note** you likely will get errors while running this command due to rate limits and such (it uses anonymous Google Translate).
   Just keep running the command over and over... it'll translate a bunch each time until it says _Machine translate complete_.

### Adding a keyboard layout

Keyboard layouts are JSON files in _internal/keyboard/layouts_. The device serves them to the UI, which uses them for paste, macros, the virtual keyboard and Type by character. Do not edit the files by hand.

Each layout has one file from the Windows layout data on [kbdlayout.info](https://kbdlayout.info). When Linux or macOS types the layout differently, the layout also has a file in _layouts/linux_ or _layouts/macos_. The device uses the file of the target system that is set in **Settings > Keyboard**, or the system that OS Services reports.

The Linux and macOS files come from two tables in _cmd/keyboard-layouts_:

- _linux.json_: read by _xkb.py_ from xkeyboard-config with libxkbcommon (pc105, the en_US.UTF-8 Compose table). Run it on Linux with `libxkbcommon` and `xkb-data` installed.
- _macos.json_: read by _macos.swift_ from the Apple layouts with `UCKeyTranslate` (ANSI keyboard type). Run it on a Mac.

To add a layout:

1. Find the layout on kbdlayout.info and note its name in the URL (for example `kbdpl1` for Polish (Programmers)).
2. Add a line to `sources` in _cmd/keyboard-layouts/main.go_: the layout id (for example `pl-PL`), the kbdlayout.info name, the key shape (`ansi`, `iso` or `jis`), the name shown in the UI, the xkb layout (for example `pl` or `ca:multix`) and the Apple layout (the part after `com.apple.keylayout.`, for example `PolishPro`). Leave the Apple layout empty when macOS has no matching layout.
3. On Linux, run `go run ./cmd/keyboard-layouts -read linux`. On a Mac, run `go run ./cmd/keyboard-layouts -read macos`. Each run reads all the layouts of that system into its table. Then run `go run ./cmd/keyboard-layouts` to write the layout files.
4. Run `go test ./internal/keyboard/ ./cmd/keyboard-layouts/`. The tests type every character of every file on the table of its system and check that the files match the tables.

When one character is on more than one key in the same layer, typing uses a letter key first, then the first key in row order. If Linux and Windows agree on a different key, set it in the `prefer` map of that source line.

### Other notes

- Run `npm run i18n:validate` to ensure that language files and settings are well-formed.
- Run `npm run i18n:find-excess` to look for extra keys in other language files that have been deleted from the master-list in _en.json_.
- Run `npm run i18n:find-dupes` to look for multiple keys in _en.json_ that have the same translated value (this is normal)
- Run `npm run i18n:find-unused` to look for keys in _en.json_ that are not referenced in the UI anywhere.
  - **Note** there are a few that are not currently used, only concern yourself with ones you obsoleted.
- Run `npm run i18n:audit` to do all the above checks.
- Using [inlang CLI](https://inlang.com/m/2qj2w8pu/app-inlang-cli) to support the npm commands.
- You can install the [Sherlock VS Code extension](https://marketplace.visualstudio.com/items?itemName=inlang.vs-code-extension) in your devcontainer.

---

**Happy coding!**

For more information, visit the [JetKVM Documentation](https://jetkvm.com/docs) or join our [Discord Server](https://jetkvm.com/discord).
