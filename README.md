# power-control

[![ci](https://github.com/STR4NG3R/power-control/actions/workflows/ci.yml/badge.svg)](https://github.com/STR4NG3R/power-control/actions/workflows/ci.yml)

[Español](README.es.md)

Turn the computers on your home network on, off, or to sleep, from any of them.

Every machine runs **`power-agent`**, a single binary for Linux, macOS and Windows.
The agents find each other on the LAN. From any node you can:

- **wake** another node with Wake-on-LAN,
- **shut down** or **suspend** another node with a signed request,
- see live metrics (CPU, memory, disks, network, processes) of any node.

An optional ESP32 relay board ([`esphome/`](esphome/)) can also cut and restore power
to boards that can't wake by LAN. It first asks the agent to shut down cleanly.

![Dashboard](docs/screenshots/dashboard.png)

> The dashboard UI is in Spanish: *encender* = wake, *apagar* = shut down,
> *suspender* = suspend, *olvidar* = forget.

## Screenshots

**Nodes.** Each row shows only the actions that are possible right now: offline
nodes can be woken, online nodes can be shut down or suspended. Each node decides
which actions it accepts.

![Nodes](docs/screenshots/nodes.png)

**Any node's metrics.** Click a node's name to see its metrics from this machine.

![Remote node](docs/screenshots/remote-node.png)

## Install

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

On **that same machine**, open <http://127.0.0.1:8770/>.

The other nodes appear within about 30 seconds. To look now, click *buscar ahora*
(search now).

### Update or uninstall

To update, run `install` again with the new binary. The token, the list of known
nodes and your options are kept.

```sh
sudo ./power-agent uninstall            # remove the service
sudo ./power-agent uninstall --purge    # also delete the token and known nodes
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

## Enable Wake-on-LAN

The agent learns each node's MAC address while the node is online, and stores it
on disk so it can wake that node later. The sleeping machine must have WoL
enabled:

| System | How | Wakes from |
|---|---|---|
| Linux, Ethernet | `nmcli connection modify "<connection>" 802-3-ethernet.wake-on-lan magic`, plus WoL in BIOS/UEFI | sleep; power-off if the BIOS supports it |
| Linux, Wi-Fi | `nmcli connection modify "<ssid>" 802-11-wireless.wake-on-wlan magic` (check `iw phy` for WoWLAN support) | sleep only |
| macOS | `sudo pmset -a womp 1` (*Settings → Energy → Wake for network access*) | sleep only; most reliable over Ethernet |
| Windows | *Device Manager → network adapter → Power Management*: allow it to wake the computer; *Advanced → Wake on Magic Packet*; WoL in BIOS. Disable *Fast Startup* to wake from power-off. | sleep; power-off if the BIOS supports it |

Machines that only wake from sleep should use `--actions suspend`, so nobody
powers them off by mistake.

To wake a MAC from the terminal: `power-agent wake AA:BB:CC:DD:EE:FF`.

## Security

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

All routes are on `http://127.0.0.1:8770`. Send `POST` and `DELETE` requests
with `Content-Type: application/json`.

| Method and path | Body | Does |
|---|---|---|
| `GET /api/nodes` | | this node and all known nodes (online, MAC, actions) |
| `GET /api/stats[?node=ID]` | | metrics of this node or of another agent |
| `POST /api/nodes/{id}/wake` | `{}` | Wake-on-LAN to the node's learned MAC |
| `POST /api/nodes/{id}/power` | `{"action":"shutdown"}` or `"suspend"` | shut down or suspend that node (or this one, with its own id) |
| `POST /api/wake` | `{"mac":"aa:bb:cc:dd:ee:ff"}` | Wake-on-LAN to any MAC |
| `POST /api/discover` | `{}` | search for nodes now |
| `DELETE /api/nodes/{id}` | `{}` | forget a node |

```sh
curl -X POST -H 'Content-Type: application/json' -d '{"action":"suspend"}' \
  http://127.0.0.1:8770/api/nodes/mac-mini/power
```

## Ports and files

| | Linux | macOS | Windows |
|---|---|---|---|
| Binary | `/usr/local/bin/power-agent` | `/usr/local/bin/power-agent` | `%ProgramFiles%\power-agent\power-agent.exe` |
| Token | `/etc/power-agent.token` | `/Library/Application Support/power-agent/token` | `%ProgramData%\power-agent\token` |
| Known nodes | `/var/lib/power-agent/nodes.json` | `.../power-agent/nodes.json` | `%ProgramData%\power-agent\nodes.json` |
| Options | `/etc/power-agent.json` | `.../power-agent/config.json` | `%ProgramData%\power-agent\config.json` |
| Service | systemd `power-agent` | LaunchDaemon `com.power-control.agent` | service `power-agent` |
| Logs | `journalctl -u power-agent` | `/var/log/power-agent.log` (crashes: `power-agent.stderr.log`) | `%ProgramData%\power-agent\power-agent.log` |

The LAN ports are **8765/tcp** and **8766/udp**. Port **8770/tcp** is loopback
only. With `ufw` on Linux, the installer prints the commands to open the LAN
ports.

## Troubleshooting

- **No other nodes appear.** Check that all nodes use the same token, are on the
  same LAN, and that the firewall allows 8765/tcp and 8766/udp. Look at the logs
  listed in the table above. For more detail, add `"log-level": "debug"` to the
  config file and restart the service.
- **"unauthorized (reloj desfasado)"**: the clocks of the two nodes differ by more
  than 60 s. Enable NTP.
- **The *wake* button is disabled.** The node's MAC isn't known yet. Turn the node
  on once with the agent running, so the agent learns its MAC.
- **Wake does nothing.** WoL is not enabled on that machine (see the table
  above), or the machine was fully powered off and it only supports waking from
  sleep.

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
