# JetKVM API

The JetKVM has an HTTP API for your own code and for AI agents. A script can
read the state of the JetKVM, take a screenshot, send keyboard and mouse input,
switch the power, mount disk images, and change settings.

| Endpoint | Use |
|---|---|
| `POST /api/rpc` | Call the methods of the web UI from your own code. |
| `GET /api/screenshot` | Get the screen of the connected computer as a JPEG image. |
| `GET /api/recording` | Record a short video clip of the screen as an H.264 stream. |
| `POST /api/mcp` | Connect an AI agent through the Model Context Protocol (MCP). |

All endpoints use the same tokens, roles, and rules.

## Before you begin

1. In the web UI, go to **Settings > Access > Agents and API**.
1. Turn on **Allow agents and API access**.
1. Select **Create API token**, select a role, and give the token a name.
1. Copy the token. The JetKVM shows it one time only.

## Make a call

Send a JSON-RPC 2.0 request with `POST` to `/api/rpc`. Put the token in the
`Authorization` header.

```sh
export JETKVM_TOKEN=jk_...
curl http://jetkvm.local/api/rpc \
  -H "Authorization: Bearer $JETKVM_TOKEN" \
  -d '{"jsonrpc":"2.0","id":1,"method":"getDeviceID"}'
```

The response is a JSON-RPC 2.0 response:

```json
{ "jsonrpc": "2.0", "id": 1, "result": "0123456789abcdef" }
```

Methods with parameters take them by name in `params`:

```sh
curl http://jetkvm.local/api/rpc \
  -H "Authorization: Bearer $JETKVM_TOKEN" \
  -d '{"jsonrpc":"2.0","id":2,"method":"setATXPowerAction","params":{"action":"power-short"}}'
```

Send one request object for each call. Batch requests are not supported.

## Take a screenshot

`GET /api/screenshot` returns the screen of the connected computer as a JPEG
image. A browser does not have to be connected. The call needs the View role.

```sh
curl http://jetkvm.local/api/screenshot \
  -H "Authorization: Bearer $JETKVM_TOKEN" \
  -o screen.jpg
```

The image is at most 1280 by 720 pixels and keeps the aspect ratio of the
screen. To read small text, get a part of the screen. A smaller part has more
detail:

```sh
curl "http://jetkvm.local/api/screenshot?region=640,0,320,180" \
  -H "Authorization: Bearer $JETKVM_TOKEN" \
  -o part.jpg
```

`region` is `x,y,width,height` in pixels of the screenshot.

If video capture is off, the JetKVM starts it for the call. That first call can
take 1 to 3 seconds. Capture stops 30 seconds after the last call.

The call returns status 503 when the computer sends no picture, for example when
it is off or asleep. While OS Services sends the video, the screenshot comes from
OS Services. A release of OS Services that cannot send screenshots also gives
status 503. To get screenshots in that case, turn off **Video** in the OS
Services settings.

## Record video

`GET /api/recording` records the screen of the connected computer and returns
an H.264 stream in Annex B format (`video/h264`). The clip starts at a
keyframe. The call needs the View role.

```sh
curl "http://jetkvm.local/api/recording?duration=45" \
  -H "Authorization: Bearer $JETKVM_TOKEN" \
  -o boot.h264
ffmpeg -f h264 -i boot.h264 -c:v copy boot.mp4
```

`duration` is the length in seconds. The default is 10 seconds. A duration
above the maximum, or one that is not a positive number, gets status 400. The
JetKVM does not shorten it. The maximum is 60 seconds, enough to record a
computer that restarts and finishes the UEFI boot. Change it with the
`setCaptureMaxDuration` method, which needs the Admin role, up to 120 seconds.

Once video is flowing, the status line is already sent, so a clip that ends
early says so in the `X-Capture-Status` trailer: `complete`, or `incomplete:`
with the reason, for example when it reached the size limit or another request
stopped the video. Check it before you trust the length of a clip.

The JetKVM records one clip at a time. A second call gets status 429 with a
`Retry-After` header. A clip also stops at 64 MiB, and says so in the trailer. If no keyframe arrives within
10 seconds, for example because the computer sends no picture, the call gets
status 504. If a browser session streams H.265, the call gets status 409. While
OS Services sends the video, the call gets status 503.

If video capture is off, the JetKVM starts it for the call and stops it after.

## Connect an AI agent

`/api/mcp` is an MCP server with the Streamable HTTP transport. An agent can see
the screen and operate the connected computer with it.

1. In the web UI, go to **Settings > Access > Agents and API**.
1. Select **Connect an agent**, select the client and a role, and give the
   token a name.
1. Run the command that the page shows. For Claude Code, the command is:

   ```sh
   claude mcp add --transport http jetkvm http://jetkvm.local/api/mcp \
     --header "Authorization: Bearer jk_..."
   ```

The role of the token sets the tools that the agent gets.

| Tool | Role | The agent can |
|---|---|---|
| `screenshot` | View | See the screen. |
| `zoom` | View | See a part of the screen in more detail, to read small text. |
| `click` | Control | Click, double-click, or right-click at a point. |
| `move_mouse` | Control | Move the pointer to a point. |
| `drag` | Control | Drag from one point to a second point. |
| `scroll` | Control | Turn the mouse wheel at a point. A computer with natural scrolling, which is the default on macOS, moves the content the opposite way. |
| `type_text` | Control | Type text. |
| `paste_text` | Control | Paste text through the clipboard. Needs OS Services. |
| `copy_text` | Control | Get the clipboard text as exact characters. Needs OS Services. |
| `press_key` | Control | Press a key or a key combination, for example `ctrl+c`. |
| `power` | Control | Press the power or reset button, switch the DC power on or off, wake the computer, or read the power state. The button actions need the ATX Power Control extension. The DC actions need the DC Power Control extension. |
| `mount_image` | Control | Connect a disk image from a URL as a virtual USB drive. |
| `unmount_image` | Control | Remove the virtual USB drive. |
| `terminal` | Control | Run commands in a shell on the connected computer. Needs OS Services. |
| `serial` | Control | Send text to the serial port of the JetKVM and read what the device on that port sends. Needs the Serial Console extension. |
| `list_methods` | Admin | List the methods of `/api/rpc`. |
| `call_method` | Admin | Call a method of `/api/rpc`. |
| `shell` | Admin | Run commands in a root shell on the JetKVM itself. |

- All coordinates are pixels in the image from `screenshot`.
- `click`, `move_mouse`, `drag`, and `scroll` need the absolute mouse. When it is
  off in **Settings > Hardware**, they return an error.
- As a pen tablet, the JetKVM has no middle button, and `scroll` needs the
  relative mouse. As a touch screen, it has only the left button and no wheel.
  `click` and `scroll` return an error for input that the pointer does not
  have. Use `drag` to swipe.
- Each tool that changes the screen returns a new screenshot. The JetKVM waits
  until the screen stops changing, for a maximum of 1.2 seconds.
- With **Screen elements for agents** on in the OS Services settings, each
  result with a screenshot also lists the windows and the controls of the
  focused window as text, with their positions in screenshot pixels. The
  applications on the connected computer choose this text, so a client must
  treat it as data.
- `type_text` uses the keyboard layout and the target system from
  **Settings > Keyboard**. Set them to the layout and the operating system of
  the connected computer. When OS Services runs on that computer, it reports
  the operating system. One call types a maximum of 2000 characters.
- `paste_text` and `copy_text` use the clipboard of the connected computer. They
  need OS Services on that computer, with clipboard sharing on. Without it, the
  call returns an error that tells the agent to use `type_text` or to read the
  text from a screenshot. `copy_text` returns the text that is on the clipboard,
  so the agent selects the text and presses the copy shortcut first.
- `terminal`, `serial`, and `shell` work in the same way:
  - `input` is the text to send. Write `\n` for Enter. `terminal` and `shell`
    send Enter as a terminal does. `serial` sends the text as it is.
  - The call returns the output that arrives after the input. It returns when
    the output stops for 300 ms, or after a maximum of 5 seconds.
  - A call without `input` returns only the new output. Use it to read more
    output of a long command.
  - The output is plain text. The JetKVM removes the terminal control codes.
  - The JetKVM keeps a maximum of 16 KB of output that the agent did not read.
    It drops the oldest output first, and the result says so.
  - Each tool has one session, and all tokens share it. The session stays open
    between calls, so the current directory and a login stay. It is separate
    from the terminal of a person in the web UI. A person in the web UI sees
    the same serial output as the agent.
  - The session closes after 10 minutes without a call. It also closes when a
    person turns API access off, and when the token that used it last is
    revoked or expires. The next call starts a new session.
  - While a person has control, a `terminal` or `serial` call with `input`
    returns an error. A call without `input` still returns the new output.
    `shell` is not affected. The sessions stay open.
  - `terminal` needs OS Services on the connected computer, with the terminal
    on. `serial` needs Serial Console as the active extension. Without them,
    the call returns an error that says what to do.
- A failed tool call returns a result with `isError` and a message that says
  what to do.

## Roles

Each token has one role. A role includes the methods of the roles before it.

| Role | The token can |
|---|---|
| View | Read the state of the JetKVM and of the connected computer. |
| Control | Operate the connected computer: keyboard, mouse, power, disk images, the OS Services terminal, and the serial console. |
| Admin | Change the settings of the JetKVM, update it, and reset it. Run commands as root on the JetKVM. |

A method that is not in the View or Control table needs the Admin role.

Some methods work only in the web UI, with every role. No token can call them
through `/api/rpc` or `call_method`. A View token or a Control token cannot
create or revoke tokens, turn API access on, take or release control, turn on
developer mode, or set the SSH key.

An Admin token is different. The `shell` tool gives it a root shell on the
JetKVM, and root can change each file and setting of the JetKVM. Thus an Admin
token can do all that a person can do in the web UI, and these methods do not
limit it.

## Errors

A failed call has an `error` object with a `code` and a `message`. The message
says what to do.

| HTTP status | Code | Cause |
|---|---|---|
| 400 | -32700 | The body is not one JSON-RPC request object. |
| 400 | -32602 | A parameter of `/api/screenshot` or `/api/recording` is not valid. |
| 401 | -32001 | The token is missing, not valid, revoked, or expired. |
| 403 | -32002 | The role of the token does not include the method. |
| 403 | -32004 | API access is off. |
| 409 | -32005 | A person is using the keyboard or mouse, or has control of them. |
| 200 | -32601 | The method does not exist. |
| 200 | -32603 | The method failed. The cause is in `data`. |
| 503 | -32603 | No screenshot is available. The message gives the cause. |

While the JetKVM has no password, it answers only to its IP addresses, its
hostname (also with `.local` and with its DNS domain), its Tailscale and
NetBird names, `localhost`, and the names in **Settings > Password and HTTPS >
Other names for this JetKVM**. It also accepts the hostname from the active
DHCPv4 lease. If the lease supplies a short hostname and a domain, it accepts
the combined name too, for example `jetkvm1.wl.lan`.

With udhcpc, JetKVM waits for a new lease update before accepting a name
from a file already on disk. It requests a renewal at startup if that file
contains a hostname. JetKVM rechecks the hostname for session offers and ICE
candidates on an open local signaling connection. If the name is no longer
valid, the browser reloads the page to show the recovery instructions.

A request with another name in its `Host` header gets HTTP status 421 and
`{"error":"Unknown host","hint":"..."}`. Add the name to the list, or set a
password. The methods `getExtraHostnames` and `setExtraHostnames` read and
write the list.

## Rules

- **A person has priority.** After a person presses a key, clicks, or scrolls in
  the web UI, input methods return error -32005 for 5 seconds. Wait and send the
  call again. Other methods are not affected. Text that a token types stops at
  that moment, and the call returns the error. A token gets the same error
  while a paste or a keyboard macro runs. A mouse move alone does not start the
  5 seconds. It extends them while they run.
- **A person can take control.** A person selects **Take control** in the web
  UI. Then input methods and input tools return error -32005 until that person
  selects **Resume**. Input that is in progress stops. Screenshots and all
  other methods continue to work, so a token can see what the person does.
  Wait and send the call again. Control also ends when that person closes or
  reloads the web UI, or when a different browser connects.
- **Tokens can expire.** A token with an expiry date stops on that date. Create a
  new token in the web UI.
- **The name of the token is visible.** While a token sends input or takes a
  screenshot, the web UI shows a border around the screen, the name of the
  token, and its last action.

## Security

- The JetKVM stores a hash of each token. It cannot show a token again.
- With `http://`, the token is sent as clear text. Use the API on a network that
  you trust, or use the Tailscale address of the JetKVM.
- While **Local network access** is off, the JetKVM accepts API calls only
  through Tailscale and WireGuard. It closes other connections without an
  answer.
- Give each script its own token with the lowest role that works. Revoke a token
  when you stop using it.
- An Admin token can change the network settings, install an update, and reset
  the JetKVM to the factory state. With the `shell` tool, it also has a root
  shell on the JetKVM. Treat an Admin token as full control of the JetKVM,
  including its tokens, developer mode, and the SSH key.
- A Control token can run commands on the connected computer with the
  `terminal` tool, when the terminal is on in the OS Services settings.

## Stability

The methods are the methods of the web UI. They follow the firmware version, and
a new version can change or remove a method. Read `getLocalVersion` if your code
depends on a version.

## Methods

The tables are generated from the handler table in `jsonrpc.go`. A parameter
with `?` is optional. To update the tables, run:

```sh
go test -run TestAPIReferenceIsCurrent -update-api-reference .
```

<!-- methods:start -->
### View

| Method | Parameters | Result |
|---|---|---|
| `getATXState` |  | object |
| `getActiveExtension` |  | string |
| `getCaptureMaxDuration` |  | number |
| `getDCPowerState` |  | object |
| `getDeviceCapabilities` |  | string[] |
| `getDeviceID` |  | string |
| `getJigglerState` |  | boolean |
| `getKeyDownState` |  | object |
| `getKeyboardLayout` |  | string |
| `getKeyboardLayoutData` |  | object |
| `getKeyboardLayouts` |  | object[] |
| `getKeyboardLedState` |  | object |
| `getKeyboardTargetSystem` |  | string |
| `getLocalVersion` |  | object |
| `getStorageDownloadState` |  | object |
| `getStorageSpace` |  | object |
| `getUsbEmulationState` |  | boolean |
| `getVideoState` |  | object |
| `getVirtualMediaState` |  | object |
| `listStorageFiles` |  | object |

### Control

| Method | Parameters | Result |
|---|---|---|
| `absMouseReport` | `x`: number, `y`: number, `buttons`: number |  |
| `cancelStorageDownload` |  |  |
| `getKeyboardMacros` |  | any |
| `getWakeOnLanDevices` |  | object[] |
| `guestClipboardGet` |  | object |
| `guestClipboardSet` | `text`: string | object |
| `keyboardReport` | `modifier`: number, `keys`: number[] |  |
| `keypressReport` | `key`: number, `press`: boolean |  |
| `mountBuiltinInstaller` |  |  |
| `mountWithHTTP` | `url`: string, `mode`: string |  |
| `mountWithStorage` | `filename`: string, `mode`: string |  |
| `relMouseReport` | `dx`: number, `dy`: number, `buttons`: number |  |
| `runKeyboardMacro` | `macro`: string |  |
| `sendWOLMagicPacket` | `macAddress`: string, `broadcastIP?`: string |  |
| `setATXPowerAction` | `action`: string |  |
| `setDCPowerState` | `enabled`: boolean |  |
| `setJigglerState` | `enabled`: boolean |  |
| `startStorageDownload` | `url`: string, `filename`: string | object |
| `unmountImage` |  |  |
| `wakeHost` |  |  |
| `wheelReport` | `wheelY`: number, `wheelX`: number |  |

### Admin

| Method | Parameters | Result |
|---|---|---|
| `checkUpdateComponents` | `params`: object, `includePreRelease`: boolean | object |
| `checkUsbDevices` | `devices`: object, `keep?`: string[] | object |
| `deleteSerialCommandHistory` |  |  |
| `deleteStorageFile` | `filename`: string |  |
| `deregisterDevice` |  |  |
| `factoryReset` |  |  |
| `generateWireguardKey` |  | string |
| `getAudioConfig` |  | object |
| `getAutoUpdateState` |  | boolean |
| `getBacklightSettings` |  | object |
| `getCameraState` |  | object |
| `getCloudState` |  | object |
| `getDefaultLogLevel` |  | string |
| `getDevChannelState` |  | boolean |
| `getDevModeState` |  | object |
| `getDisplayRotation` |  | object |
| `getDisplaySchedule` |  | object |
| `getEDID` |  | string |
| `getEDIDPresets` |  | object[] |
| `getExtraHostnames` |  | string[] |
| `getHostDisplayIdleMode` |  | object |
| `getJigglerConfig` |  | object |
| `getLocalAuthSessionTimeout` |  | number |
| `getLocalLoopbackOnly` |  | boolean |
| `getMicrophoneState` |  | object |
| `getMqttSettings` |  | object |
| `getMqttStatus` |  | object |
| `getNetbirdStatus` |  | object |
| `getNetworkSettings` |  | object |
| `getNetworkState` |  | object |
| `getOsServicesSettings` |  | object |
| `getPublicIPAddresses` | `refresh`: boolean | object[] |
| `getSSHKeyState` |  | string |
| `getSerialCommandHistory` |  | string[] |
| `getSerialSettings` |  | object |
| `getStreamQualityFactor` |  | number |
| `getSupportedVideoCodecs` |  | string[] |
| `getTLSState` |  | object |
| `getTailscaleStatus` |  | object |
| `getTimezones` |  | string[] |
| `getUpdateStatus` |  | object |
| `getUsbConfig` |  | object |
| `getUsbDevices` |  | object |
| `getUsbPointerType` |  | string |
| `getVNCState` |  | object |
| `getVideoCodecPreference` |  | string |
| `getVideoLogStatus` |  | string |
| `getVideoSleepMode` |  | object |
| `getWireguardSettings` |  | object |
| `getWireguardStatus` |  | object |
| `guestFileDrop` | `drop`: object | object |
| `guestUpdateStart` |  |  |
| `loginNetbird` | `setupKey`: string |  |
| `loginTailscale` | `authKey`: string |  |
| `logoutNetbird` |  |  |
| `logoutTailscale` |  |  |
| `parseWireguardConfig` | `text`: string | object |
| `reboot` | `force`: boolean |  |
| `renewDHCPLease` |  |  |
| `retryTailscaleCertificate` |  |  |
| `sendCustomCommand` | `command`: string |  |
| `setActiveExtension` | `extensionId`: string |  |
| `setAudioConfig` | `params`: object |  |
| `setAutoUpdateState` | `enabled`: boolean | boolean |
| `setBacklightSettings` | `params`: object |  |
| `setCaptureMaxDuration` | `seconds`: number |  |
| `setCloudUrl` | `apiUrl`: string, `appUrl`: string |  |
| `setDCRestoreState` | `state`: number |  |
| `setDefaultLogLevel` | `level`: string |  |
| `setDevChannelState` | `enabled`: boolean |  |
| `setDisplayRotation` | `params`: object |  |
| `setDisplaySchedule` | `params`: object |  |
| `setEDID` | `edid`: string |  |
| `setExtraHostnames` | `hostnames`: string[] | string[] |
| `setHostDisplayIdleMode` | `enabled`: boolean |  |
| `setJigglerConfig` | `jigglerConfig`: object |  |
| `setKeyboardLayout` | `layout`: string |  |
| `setKeyboardMacros` | `params`: object | any |
| `setKeyboardTargetSystem` | `system`: string |  |
| `setLocalAuthSessionTimeout` | `timeoutMinutes`: number |  |
| `setLocalLoopbackOnly` | `enabled`: boolean |  |
| `setMqttSettings` | `settings`: object |  |
| `setNetbirdEnabled` | `enabled`: boolean |  |
| `setNetbirdManagementURL` | `managementURL`: string |  |
| `setNetworkSettings` | `settings`: object | object |
| `setOsServicesSettings` | `settings`: object | object |
| `setSerialCommandHistory` | `commandHistory`: string[] |  |
| `setSerialSettings` | `settings`: object |  |
| `setStreamQualityFactor` | `factor`: number |  |
| `setTLSState` | `state`: object |  |
| `setTailscaleControlURL` | `controlURL`: string |  |
| `setTailscaleEnabled` | `enabled`: boolean |  |
| `setTailscaleExitNode` | `enabled`: boolean |  |
| `setTerminalPaused` | `terminalPaused`: boolean |  |
| `setUsbConfig` | `usbConfig`: object |  |
| `setUsbDevices` | `devices`: object |  |
| `setUsbEmulationState` | `enabled`: boolean |  |
| `setUsbPointerType` | `type`: string |  |
| `setVNCEnabled` | `enabled`: boolean | object |
| `setVideoCodecPreference` | `codec`: string |  |
| `setVideoSleepMode` | `duration`: number |  |
| `setWakeOnLanDevices` | `params`: object |  |
| `setWireguardSettings` | `settings`: object |  |
| `startStorageFileUpload` | `filename`: string, `size`: number | object |
| `switchTailscaleToBuiltin` |  |  |
| `testMqttConnection` | `settings`: object | object |
| `tryUpdate` |  |  |
| `tryUpdateComponents` | `params`: object, `includePreRelease`: boolean, `resetConfig`: boolean |  |

### Web UI only

| Method | Parameters | Result |
|---|---|---|
| `createApiToken` | `name`: string, `role`: string, `client`: string, `expiresInDays?`: number | object |
| `emitTestLog` | `level`: string |  |
| `getApiAccess` |  | object |
| `getLocalAccess` |  | object |
| `revokeApiToken` | `id`: string |  |
| `setApiAccessEnabled` | `enabled`: boolean |  |
| `setDevModeState` | `enabled`: boolean |  |
| `setLocalAccess` | `enabled`: boolean | object |
| `setPersonControl` | `held`: boolean |  |
| `setSSHKeyState` | `sshKey`: string |  |
| `setVNCPassword` | `password`: string | object |
| `setVideoSchedule` | `periodUs`: number, `shiftUs`: number |  |
| `setVideoStreamPaused` | `paused`: boolean, `hiddenTab`: boolean |  |
| `startCloudAdoption` |  | string |

<!-- methods:end -->
