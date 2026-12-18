# power-agent

Agente para Linux, macOS y Windows. Cada equipo de la LAN corre uno. Juntos se
descubren solos, y desde cualquiera de ellos puedes **encender** (Wake-on-LAN),
**apagar** o **suspender** a los demás. También muestran métricas tipo bashtop de
cualquier nodo.

Habla el mismo protocolo que el ESP32 (`esphome/`), que sigue funcionando sin
reflashear.

## Instalar

1. Descarga el archivo de tu sistema en **Releases** y descomprímelo:

   | Sistema | Archivo |
   |---|---|
   | Linux PC / NAS x86 | `linux_amd64` |
   | Orange Pi 5, CM3588, Raspberry Pi 4/5 (64 bits) | `linux_arm64` |
   | Raspberry Pi 32 bits | `linux_armv7` |
   | Mac Apple Silicon (M1–M4) | `darwin_arm64` |
   | Mac Intel | `darwin_amd64` |
   | Windows | `windows_amd64` |

2. Instala el servicio. **Todos los nodos y el ESP32 deben usar el mismo token.**

   ```sh
   # Linux / macOS
   sudo ./power-agent install
   ```
   En macOS, si lo descargaste con el navegador, quita antes la cuarentena (el
   binario no está firmado por Apple): `xattr -d com.apple.quarantine power-agent`
   ```powershell
   # Windows (PowerShell como administrador)
   .\power-agent.exe install
   ```

   El instalador pide el token y no lo muestra. Si lo dejas vacío, genera uno
   nuevo. Para el primer nodo, puedes dejarlo vacío y copiar después el archivo
   del token a los demás. También puedes usar el `agent_token` de
   `esphome/secrets.yaml`, o pasar un archivo con `--token-from ARCHIVO`.

3. Abre el dashboard **en ese mismo equipo**: <http://127.0.0.1:8770/>

Para actualizar, vuelve a ejecutar `install` con el binario nuevo. El token y la
lista de nodos se conservan.

## Opciones por nodo

Se pasan a `install`, que las guarda en el servicio:

| Opción | Por defecto | Para qué |
|---|---|---|
| `--actions` | `shutdown,suspend` | Qué pueden pedir **otros** nodos a este. `--actions suspend` = nadie lo apaga del todo. |
| `--node-id` | hostname | Nombre en la red. En el ESP32 es el campo `agent:`. |
| `--dry-run` | no | Registra las órdenes pero no apaga ni suspende. |
| `--lan-cidr` | — | Red adicional considerada LAN, por ejemplo `10.8.0.0/24`. |

Ejemplos:

```sh
sudo ./power-agent install --actions suspend          # laptop o Mac por Wi-Fi: solo suspender
sudo ./power-agent install --actions shutdown         # NAS controlado por el relé del ESP32
```

Desinstalar: `sudo ./power-agent uninstall` (`--purge` borra también el token y
los nodos).

## Wake-on-LAN

El agente aprende la MAC de cada nodo mientras está encendido, y la guarda en
disco para poder despertarlo después. Desde el dashboard, el botón **encender**
envía el paquete mágico por la LAN. Desde la terminal:
`power-agent wake AA:BB:CC:DD:EE:FF`.

El equipo dormido debe tener WoL activado:

| Sistema | Cómo activarlo | Despierta desde |
|---|---|---|
| Linux, Ethernet | `nmcli connection modify "<conexión>" 802-3-ethernet.wake-on-lan magic` y WoL en la BIOS | suspensión; apagado si la BIOS lo permite |
| Linux, Wi-Fi | `nmcli connection modify "<red>" 802-11-wireless.wake-on-wlan magic` (si la tarjeta lo soporta: `iw phy` → WoWLAN) | solo suspensión |
| macOS | `sudo pmset -a womp 1` (Ajustes → Energía → "Despertar para acceso a la red") | solo suspensión, mejor por Ethernet |
| Windows | Administrador de dispositivos → adaptador → *Administración de energía* y *Opciones avanzadas* → "Wake on Magic Packet"; WoL en la BIOS | suspensión; apagado si la BIOS lo permite. Desactiva "Inicio rápido" para despertar desde apagado. |

Para equipos que solo despiertan desde suspensión, instala con
`--actions suspend`.

## Seguridad

- **Dashboard y API REST: solo `127.0.0.1:8770`.** No escucha en la red. Rechaza
  peticiones cuyo `Host` no sea `127.0.0.1`, `localhost` o `[::1]`, lo que evita
  el DNS rebinding. También rechaza un `Origin` distinto al propio, un
  `Sec-Fetch-Site` cruzado, y escrituras que no sean `application/json`. Esto
  bloquea formularios y `fetch` de otras páginas abiertas en tu navegador. No
  responde CORS.
- **Entre nodos: solo LAN.** Se ignoran paquetes y conexiones desde IPs fuera de
  tus redes locales privadas. Eso incluye Tailscale u otras VPN, Docker e
  internet.
- **Descubrimiento (UDP 8766):** paquetes firmados con HMAC-SHA256, con una clave
  derivada del token. El token no viaja por la red. Las respuestas se aceptan
  solo con un nonce propio reciente y la IP firmada igual a la IP real.
- **API entre nodos (TCP 8765, `/v1/*`):** cada petición va firmada con HMAC sobre
  método, ruta, nodo destino, hora (±60 s, mantén NTP activo) y cuerpo. Lleva un
  nonce de un solo uso.
- **Compatibilidad con el ESP32:** `GET /health` (sin auth) y `POST /shutdown` con
  `X-Token`. Ese token va en claro por la LAN, igual que antes. Úsalo solo en tu
  red de casa.
- Token y lista de nodos con permisos `600`. En Windows, la ACL los deja solo
  para SYSTEM y Administradores.

## API REST local

Todas las rutas están en `http://127.0.0.1:8770`. Los `POST` llevan
`-H 'Content-Type: application/json'`.

| Método y ruta | Cuerpo | Qué hace |
|---|---|---|
| `GET /api/nodes` | | este nodo y los conocidos (online, MAC, acciones) |
| `GET /api/stats[?node=ID]` | | métricas de este nodo o de otro agente |
| `POST /api/nodes/{id}/wake` | `{}` | WoL a la MAC aprendida del nodo |
| `POST /api/nodes/{id}/power` | `{"action":"shutdown"}` o `"suspend"` | apaga o suspende ese nodo (o este, si es su id) |
| `POST /api/wake` | `{"mac":"aa:bb:cc:dd:ee:ff"}` | WoL a cualquier MAC |
| `POST /api/discover` | `{}` | busca nodos ya |
| `DELETE /api/nodes/{id}` | `{}` | olvida un nodo |

```sh
curl -s -X POST -H 'Content-Type: application/json' -d '{"action":"suspend"}' \
  http://127.0.0.1:8770/api/nodes/mac-mini-de-xx/power
```

## Puertos y archivos

| | Linux | macOS | Windows |
|---|---|---|---|
| Binario | `/usr/local/bin/power-agent` | `/usr/local/bin/power-agent` | `%ProgramFiles%\power-agent\power-agent.exe` |
| Token | `/etc/power-agent.token` | `/Library/Application Support/power-agent/token` | `%ProgramData%\power-agent\token` |
| Nodos | `/var/lib/power-agent/nodes.json` | `.../power-agent/nodes.json` | `%ProgramData%\power-agent\nodes.json` |
| Servicio | systemd `power-agent` | LaunchDaemon `com.power-control.agent` | servicio `power-agent` |
| Logs | `journalctl -u power-agent` | `/var/log/power-agent.log` | — |

Puertos: **8765/tcp** y **8766/udp** en la LAN, y **8770/tcp** solo en loopback.
El instalador abre el firewall en macOS y en Windows (solo perfiles privado y
dominio). En Linux con `ufw`, te indica el comando para abrirlos.

## Desarrollo

```sh
make test                  # go vet + go test -race
make build                 # binario para este sistema
make dist VERSION=v1.0.0   # todos los sistemas en dist/ + SHA256SUMS
./power-agent run --token-file /tmp/token --state-file /tmp/nodes.json --dry-run
```

Una etiqueta `v*` publica un Release con los binarios (`.github/workflows/release.yml`).
