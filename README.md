# power-control

[![ci](https://github.com/STR4NG3R/power-control/actions/workflows/ci.yml/badge.svg)](https://github.com/STR4NG3R/power-control/actions/workflows/ci.yml)

[Español](README.es.md)

Turn the computers on your home network on, off, or to sleep, from any of them.

Every machine runs **`power-agent`**, a single binary for Linux, macOS and Windows.
The agents find each other on the LAN. From any node you can:

- **wake** another node with Wake-on-LAN,
- **shut down** or **suspend** another node with a signed request,
- see live metrics of any node: CPU, memory, disks, network, processes, and
  temperatures of the CPU, GPU, disks and board.

An optional ESP32 relay board ([`esphome/`](esphome/)) can also cut and restore power
to boards that can't wake by LAN. It first asks the agent to shut down cleanly.

![Dashboard](docs/screenshots/dashboard.png)

> The dashboard UI is in Spanish: *encender* = wake, *apagar* = shut down,
> *suspender* = suspend, *olvidar* = forget, *cerrar sesión* = log out,
> *activar WoL* = enable WoL, *sin soporte de WoL* = no WoL support.

## Screenshots

**Login.** The dashboard asks for the user created during install.

![Login](docs/screenshots/login.png)

**Nodes.** Each row shows only the actions that are possible right now: offline
nodes can be woken, online nodes can be shut down or suspended. Each node decides
which actions it accepts. Under the status, every node reports whether it can be
woken by LAN. Nodes without WoL support get no *wake* button.

After *wake*, *shut down* or *suspend*, the row shows *encendiendo…*,
*apagando…* or *suspendiendo…* until the node actually answers or stops
answering, checked every 2 s. Every agent also checks the online nodes every
10 s, so a machine turned off from anywhere else shows as offline within about
20 s.

![Nodes](docs/screenshots/nodes.png)

**Any node's metrics.** Click a node's name to see its metrics from this machine.

![Remote node](docs/screenshots/remote-node.png)

## Install

### Quick install

**Linux and macOS**

```sh
curl -fsSL https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.sh | sh
```

**Windows**: PowerShell as Administrator

```powershell
irm https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.ps1 | iex
```

The script picks the build for your system and architecture, downloads the
latest release, checks its SHA256, and runs `power-agent install`. It asks for
the dashboard user, the token and Wake-on-LAN in your terminal. To pass
[options](#per-node-options):

```sh
curl -fsSL https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.sh | sh -s -- --actions suspend
```
```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.ps1))) --actions suspend
```

Run the same command again to update. The manual steps below do the same thing
by hand.

### 1. Download

Get the archive for each machine from
[**Releases**](https://github.com/STR4NG3R/power-control/releases/latest):

| Machine | Archive |
|---|---|
| Linux PC or x86 NAS | `power-agent_<version>_linux_amd64.tar.gz` |
| ARM boards, 64-bit (Orange Pi 5, CM3588, Raspberry Pi 4/5) | `..._linux_arm64.tar.gz` |
| Raspberry Pi, 32-bit OS | `..._linux_armv7.tar.gz` |
| Mac with Apple Silicon (M1–M4) | `..._darwin_arm64.tar.gz` |
| Mac with Intel | `..._darwin_amd64.tar.gz` |
| Windows | `..._windows_amd64.zip` (or `windows_arm64`) |

`SHA256SUMS` in the release lets you verify the download.

### 2. Install the service

The first install asks you to create the **dashboard user and password**. The
default user is `admin`, and the password needs at least 8 characters. You can
change both later with [`power-agent passwd`](#dashboard-user-and-password).

All nodes, and the ESP32 if you use it, must share **the same token**. On the first
machine, leave the token prompt empty and the installer generates one. Copy that
token file to the other machines.

**Linux**

```sh
tar xzf power-agent_*_linux_amd64.tar.gz
cd power-agent_*_linux_amd64
sudo ./power-agent install
```

The binary goes to `/usr/local/bin`, and a systemd service named `power-agent` is
created and started. The token is stored at `/etc/power-agent.token`.

**macOS**

```sh
tar xzf power-agent_*_darwin_arm64.tar.gz
cd power-agent_*_darwin_arm64
xattr -d com.apple.quarantine power-agent   # the binary is not signed by Apple
sudo ./power-agent install
```

This creates a LaunchDaemon (`com.power-control.agent`) and allows the binary
through the macOS firewall.

**Windows**: open PowerShell **as Administrator**:

```powershell
Expand-Archive power-agent_*_windows_amd64.zip -DestinationPath .
cd power-agent_*_windows_amd64
.\power-agent.exe install
```

This creates a Windows service (`power-agent`) and a firewall rule for Private and
Domain networks. If your network is marked *Public*, change it to *Private*.

**Other nodes: reuse the token**

```sh
# Copy the token from the first node, for example:
#   Linux:   /etc/power-agent.token
#   macOS:   /Library/Application Support/power-agent/token
#   Windows: C:\ProgramData\power-agent\token
sudo ./power-agent install --token-from ./token
```

You can also paste it at the prompt. The prompt does not echo the token. If you
use the ESP32, the token is `agent_token` in `esphome/secrets.yaml`.

### 3. Open the dashboard

On **that same machine**, open <http://127.0.0.1:8770/> and log in.

The other nodes appear within about 30 seconds. To look now, click *buscar ahora*
(search now).

### Dashboard user and password

Each machine has its own dashboard user. To create it, or to reset a forgotten
password:

```sh
sudo power-agent passwd                # asks for user (default: current) and password twice
sudo power-agent passwd --user ana     # also rename the user
```

On Windows, run `power-agent.exe passwd` in an Administrator console.

Changing the password logs out every open session. Without a terminal (scripts),
`passwd` reads a single line from stdin: `echo 'new-password' | sudo power-agent passwd`.

If the install ran without a terminal, no user was created. The dashboard then
shows how to create one, and gives no access until you do.

### Update or uninstall

To update, run `install` again with the new binary. The token, the list of known
nodes and your options are kept.

```sh
sudo ./power-agent uninstall            # remove the service
sudo ./power-agent uninstall --purge    # also delete the token, dashboard user, options and known nodes
```

## Per-node options

Pass these to `install`. It saves them in a config file (see
[Ports and files](#ports-and-files)), and the service runs
`power-agent run --config <file>`. Each `install` keeps the options saved before
and applies the ones you pass on top. `--reset-options` starts again from the
defaults. You can also edit the file by hand and restart the service.

| Option | Default | Meaning |
|---|---|---|
| `--actions` | `shutdown,suspend` | What **other** nodes may ask this one to do. |
| `--node-id` | hostname | Name on the network. The ESP32's `agent:` field refers to it. |
| `--dry-run` | off | Log power requests without acting on them. |
| `--lan-cidr` | — | Extra network to treat as LAN, for example `10.8.0.0/24`. Repeatable; passing it again replaces the whole list. |
| `--auth-file` | see [Ports and files](#ports-and-files) | Dashboard user and password hash (created with `passwd`). |
| `--no-auth` | off | Dashboard without login. For testing only. |
| `--wol-keep` | off | Turn Wake-on-LAN back on at boot and if it gets disabled. Set by `wol enable`. |
| `--log-file` | Linux: none (journald); macOS and Windows: set by `install` | Log file, rotated at 5 MiB (one `.1` copy kept). Empty = stderr only. |

```sh
sudo ./power-agent install --actions suspend    # laptop or Mac on Wi-Fi: suspend only
sudo ./power-agent install --actions shutdown   # NAS behind the ESP32 relay
sudo ./power-agent install                      # later update: keeps --actions
```

The config file is JSON with the same option names:

```json
{ "actions": "suspend", "node-id": "mac-mini", "lan-cidr": ["10.8.0.0/24"] }
```

Run `power-agent run -h` for every option.

## Wake-on-LAN

The agent learns each node's MAC address while the node is online, and stores it
on disk so it can wake that node later. The sleeping machine must have WoL
enabled on its network card.

### Detect and enable it

`power-agent` checks the network card of each machine and tells you whether it
supports Wake-on-LAN:

```sh
power-agent wol              # status of every physical interface
sudo power-agent wol enable  # enable it where supported
```

```text
Wake-on-LAN: SOPORTADO pero DESACTIVADO (activalo con 'power-agent wol enable')
  enp1s0f1       ethernet 98:28:a6:26:e1:7d soportado   desactivado
  wlp2s0         wifi     7c:76:35:8d:2d:72 soportado   desactivado  <- LAN
                 Wi-Fi: solo despierta desde suspension
```

- **During `install`**, the agent shows this status. If WoL is supported but off,
  it asks whether to enable it. If the card has no WoL support, it warns you
  that this machine can't be woken by LAN.
- **In the dashboard**, the *activar WoL* button on your own row enables it.
- **Other nodes see the result.** Each agent announces its WoL status, so the
  node list shows *WoL activado*, *WoL desactivado* or *sin soporte de WoL*.
- **It stays on.** After enabling, the agent saves `wol-keep` in its options and
  turns WoL back on at boot, or if a driver reload clears it.

What it checks and changes on each system:

| System | Check | Enable |
|---|---|---|
| Linux, Ethernet | `ethtool` WoL flags (ioctl) and `device/power/wakeup` | magic packet on the card, wakeup allowed, and `802-3-ethernet.wake-on-lan magic` in NetworkManager profiles |
| Linux, Wi-Fi | `iw phy … info` / `wowlan show` (needs `iw`) | `iw phy … wowlan enable magic-packet`, and `wake-on-wlan magic` in the active NetworkManager profile |
| macOS | `pmset -g cap` / `womp` | `pmset -a womp 1` |
| Windows | `Get-NetAdapterPowerManagement`, `powercfg /devicequery wake_armed`, Fast Startup | `Set-NetAdapterPowerManagement -WakeOnMagicPacket Enabled` and `powercfg /deviceenablewake` |

The **BIOS/UEFI** setting, needed to wake from power-off, can't be read from the
operating system. Check it by hand.

### Manual setup and limits

| System | How | Wakes from |
|---|---|---|
| Linux, Ethernet | `nmcli connection modify "<connection>" 802-3-ethernet.wake-on-lan magic`, plus WoL in BIOS/UEFI | sleep; power-off if the BIOS supports it |
| Linux, Wi-Fi | `nmcli connection modify "<ssid>" 802-11-wireless.wake-on-wlan magic` (check `iw phy` for WoWLAN support) | sleep only |
| macOS | `sudo pmset -a womp 1` (*Settings → Energy → Wake for network access*) | sleep only; most reliable over Ethernet |
| Windows | *Device Manager → network adapter → Power Management*: allow it to wake the computer; *Advanced → Wake on Magic Packet*; WoL in BIOS. Disable *Fast Startup* to wake from power-off. | sleep; power-off if the BIOS supports it |

Machines that only wake from sleep should use `--actions suspend`, so nobody
powers them off by mistake.

To wake a MAC from the terminal: `power-agent wake AA:BB:CC:DD:EE:FF`.

## Temperatures

The *temperaturas* box groups sensors into CPU, GPU, disks (*discos*), board
(*placa*), network (*red*) and battery. Each bar turns yellow or red at that
sensor's own limits when it reports them, or otherwise at defaults per group
(for example 50/60 °C for disks and 75/90 °C for CPUs).

| Source | Linux | macOS | Windows |
|---|---|---|---|
| CPU, board, Wi-Fi, NVMe, AMD/Intel/ARM GPU | kernel sensors (`/sys/class/hwmon`, thermal zones) | SMC sensors, if the system exposes them | ACPI thermal zones (often only one, or none) |
| SATA/USB disks | `smartctl` from **smartmontools**, or the `drivetemp` module | `smartctl` (`brew install smartmontools`) | storage reliability counters (`Get-StorageReliabilityCounter`), or `smartctl` |
| NVIDIA GPU | `nvidia-smi` | — | `nvidia-smi` |

Disk temperatures are read every 5 minutes with `smartctl -n standby`, so
sleeping disks in a NAS are **not woken up**. They show as *en reposo*
(standby). On Windows, CPU temperature usually needs vendor tools; the agent
shows what the system exposes.

## Security

- **Dashboard login.** The password is stored as PBKDF2-SHA256 with 600,000
  iterations and a random salt, in a file only root/Administrators can read.
  Logging in creates a session cookie (`HttpOnly`, `SameSite=Strict`, 12 hours).
  Login attempts are limited to 10 per minute. `power-agent passwd` closes every
  session.
- **The dashboard and REST API listen only on `127.0.0.1:8770`.** They are not
  reachable from the network. Requests are rejected when the `Host` is not
  `127.0.0.1`, `localhost` or `[::1]` (this blocks DNS rebinding). They are also
  rejected when the `Origin` is not the dashboard itself, when `Sec-Fetch-Site`
  is cross-site, or when a write is not `application/json`. That stops other web
  pages open in your browser from sending commands. No CORS headers are ever sent.
- **Between nodes: LAN only.** Packets and connections from outside your private
  local networks are ignored. That includes Tailscale and other VPNs, Docker
  bridges, and the internet.
- **Discovery (UDP 8766)** packets are signed with HMAC-SHA256, using a key
  derived from the token. The token itself never goes over UDP. A reply is
  accepted only if it answers a recent query of ours and its signed IP matches
  the real source IP.
- **Node-to-node API (TCP 8765, `/v1/*`)**: every request is signed over the
  method, path, target node, timestamp (±60 s, so keep NTP on) and body, and
  carries a one-time nonce.
- **ESP32 compatibility**: `GET /health` (no auth) and `POST /shutdown` with an
  `X-Token` header. That token travels in clear text on the LAN, so only use it
  on your home network.
- The token and node list are `chmod 600`. On Windows, their ACL allows only
  SYSTEM and Administrators.

## Local REST API

All routes are on `http://127.0.0.1:8770` and need a session: log in once with
`POST /api/login` and send the cookie it returns. Send `POST` and `DELETE`
requests with `Content-Type: application/json`.

| Method and path | Body | Does |
|---|---|---|
| `POST /api/login` | `{"user":"admin","password":"..."}` | starts a session (cookie) |
| `POST /api/logout` | `{}` | ends the session |
| `GET /api/auth` | | whether a user exists and who is logged in (no session needed) |
| `GET /api/wol[?refresh=1]` | | Wake-on-LAN status of this machine, per interface |
| `POST /api/wol/enable` | `{}` | enable Wake-on-LAN on this machine |
| `GET /api/nodes` | | this node and all known nodes (online, MAC, actions) |
| `GET /api/stats[?node=ID]` | | metrics of this node or of another agent |
| `POST /api/nodes/{id}/wake` | `{}` | Wake-on-LAN to the node's learned MAC |
| `POST /api/nodes/{id}/power` | `{"action":"shutdown"}` or `"suspend"` | shut down or suspend that node (or this one, with its own id) |
| `POST /api/wake` | `{"mac":"aa:bb:cc:dd:ee:ff"}` | Wake-on-LAN to any MAC |
| `POST /api/discover` | `{}` | search for nodes now |
| `DELETE /api/nodes/{id}` | `{}` | forget a node |

```sh
J='Content-Type: application/json'
curl -c /tmp/pa.jar -H "$J" -d '{"user":"admin","password":"your-password"}' http://127.0.0.1:8770/api/login
curl -b /tmp/pa.jar -H "$J" -d '{"action":"suspend"}' http://127.0.0.1:8770/api/nodes/mac-mini/power
```

## Ports and files

| | Linux | macOS | Windows |
|---|---|---|---|
| Binary | `/usr/local/bin/power-agent` | `/usr/local/bin/power-agent` | `%ProgramFiles%\power-agent\power-agent.exe` |
| Token | `/etc/power-agent.token` | `/Library/Application Support/power-agent/token` | `%ProgramData%\power-agent\token` |
| Known nodes | `/var/lib/power-agent/nodes.json` | `.../power-agent/nodes.json` | `%ProgramData%\power-agent\nodes.json` |
| Dashboard user | `/etc/power-agent.auth` | `.../power-agent/auth` | `%ProgramData%\power-agent\auth` |
| Options | `/etc/power-agent.json` | `.../power-agent/config.json` | `%ProgramData%\power-agent\config.json` |
| Service | systemd `power-agent` | LaunchDaemon `com.power-control.agent` | service `power-agent` |
| Logs | `journalctl -u power-agent` | `/var/log/power-agent.log` (crashes: `power-agent.stderr.log`) | `%ProgramData%\power-agent\power-agent.log` |

The LAN ports are **8765/tcp** and **8766/udp**. Port **8770/tcp** is loopback
only. With `ufw` on Linux, the installer prints the commands to open the LAN
ports.

## Troubleshooting

- **Forgot the dashboard password.** Run `sudo power-agent passwd` on that machine.
- **No other nodes appear.** Check that all nodes use the same token, are on the
  same LAN, and that the firewall allows 8765/tcp and 8766/udp. Look at the logs
  listed in the table above. For more detail, add `"log-level": "debug"` to the
  config file and restart the service.
- **"unauthorized (reloj desfasado)"**: the clocks of the two nodes differ by more
  than 60 s. Enable NTP.
- **The *wake* button is disabled.** The node's MAC isn't known yet. Turn the node
  on once with the agent running, so the agent learns its MAC.
- **Wake does nothing.** Run `power-agent wol` on that machine. WoL may be off,
  unsupported, or only able to wake from sleep (Wi-Fi, Macs). To wake from
  power-off, WoL must also be enabled in the BIOS.

## Development

```sh
cd agent
make test                  # go vet + go test -race
make build                 # binary for this system
make dist VERSION=v1.0.0   # every platform into dist/ + SHA256SUMS
./power-agent run --token-file /tmp/token --state-file /tmp/nodes.json --dry-run
```

To publish a release with the binaries, push a `v*` tag:
`git tag v1.0.0 && git push origin v1.0.0`.

Layout:

- `agent/`: Go source (`cmd/power-agent`, `internal/...`). The dashboard is
  embedded from `internal/server/web`.
- `esphome/`: ESP32-S3 relay firmware and its `power_discovery` component.
- `.github/workflows/`: CI (tests on Linux, macOS and Windows) and release.
