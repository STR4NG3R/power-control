# power-control

[![ci](https://github.com/STR4NG3R/power-control/actions/workflows/ci.yml/badge.svg)](https://github.com/STR4NG3R/power-control/actions/workflows/ci.yml)

[English](README.md)

Enciende, apaga o suspende los equipos de tu red de casa desde cualquiera de ellos.

Cada equipo corre **`power-agent`**, un solo binario para Linux, macOS y Windows.
Los agentes se encuentran solos en la LAN. Desde cualquier nodo puedes:

- **encender** otro nodo con Wake-on-LAN,
- **apagar** o **suspender** otro nodo con una petición firmada,
- ver las métricas en vivo de cualquier nodo: CPU, memoria, discos, red,
  procesos, y temperaturas de CPU, GPU, discos y placa.

Una placa ESP32 con relés, opcional ([`esphome/`](esphome/)), también puede cortar
y devolver la energía a placas que no despiertan por red. Antes le pide al agente
un apagado ordenado.

![Dashboard](docs/screenshots/dashboard.png)

## Capturas

**Inicio de sesión.** El dashboard pide el usuario creado durante la instalación.

![Inicio de sesión](docs/screenshots/login.png)

**Nodos.** Cada fila muestra solo las acciones posibles en ese momento: a los
nodos offline se les puede encender, y a los online apagar o suspender. Cada nodo
decide qué acciones acepta. Bajo el estado, cada nodo indica si se puede
encender por red. A los nodos sin soporte de WoL no se les muestra el botón
*encender*.

Tras *encender*, *apagar* o *suspender*, la fila muestra *encendiendo…*,
*apagando…* o *suspendiendo…* hasta que el nodo de verdad responde o deja de
responder (se comprueba cada 2 s). Además, cada agente revisa los nodos online
cada 10 s, así que un equipo apagado desde cualquier otro sitio aparece offline
en unos 20 s.

![Nodos](docs/screenshots/nodes.png)

**Métricas de cualquier nodo.** Haz clic en el nombre de un nodo para ver sus
métricas desde este equipo.

![Nodo remoto](docs/screenshots/remote-node.png)

## Instalar

### Instalación rápida

**Linux y macOS**

```sh
curl -fsSL https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.sh | sh
```

**Windows**: PowerShell como administrador

```powershell
irm https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.ps1 | iex
```

El script elige la versión para tu sistema y arquitectura, descarga el último
release, verifica su SHA256 y ejecuta `power-agent install`. Te pregunta en la
terminal el usuario del dashboard, el token y Wake-on-LAN. Para pasar
[opciones](#opciones-por-nodo):

```sh
curl -fsSL https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.sh | sh -s -- --actions suspend
```
```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.ps1))) --actions suspend
```

Vuelve a ejecutar el mismo comando para actualizar. Los pasos manuales de abajo
hacen lo mismo a mano.

### 1. Descargar

Baja el archivo de cada equipo desde
[**Releases**](https://github.com/STR4NG3R/power-control/releases/latest):

| Equipo | Archivo |
|---|---|
| PC Linux o NAS x86 | `power-agent_<versión>_linux_amd64.tar.gz` |
| Placas ARM de 64 bits (Orange Pi 5, CM3588, Raspberry Pi 4/5) | `..._linux_arm64.tar.gz` |
| Raspberry Pi con sistema de 32 bits | `..._linux_armv7.tar.gz` |
| Mac con Apple Silicon (M1–M4) | `..._darwin_arm64.tar.gz` |
| Mac Intel | `..._darwin_amd64.tar.gz` |
| Windows | `..._windows_amd64.zip` (o `windows_arm64`) |

El archivo `SHA256SUMS` del release sirve para verificar la descarga.

### 2. Instalar el servicio

La primera instalación pide crear el **usuario y la contraseña del dashboard**.
El usuario por defecto es `admin`, y la contraseña necesita al menos 8
caracteres. Puedes cambiar ambos después con
[`power-agent passwd`](#usuario-y-contraseña-del-dashboard).

Todos los nodos, y el ESP32 si lo usas, deben compartir **el mismo token**. En el
primer equipo, deja vacía la pregunta del token y el instalador genera uno.
Copia ese archivo de token a los demás equipos.

**Linux**

```sh
tar xzf power-agent_*_linux_amd64.tar.gz
cd power-agent_*_linux_amd64
sudo ./power-agent install
```

El binario se copia a `/usr/local/bin`, y se crea y arranca el servicio systemd
`power-agent`. El token queda en `/etc/power-agent.token`.

**macOS**

```sh
tar xzf power-agent_*_darwin_arm64.tar.gz
cd power-agent_*_darwin_arm64
xattr -d com.apple.quarantine power-agent   # el binario no está firmado por Apple
sudo ./power-agent install
```

Se crea un LaunchDaemon (`com.power-control.agent`) y se permite el binario en el
firewall de macOS.

**Windows**: abre PowerShell **como administrador**:

```powershell
Expand-Archive power-agent_*_windows_amd64.zip -DestinationPath .
cd power-agent_*_windows_amd64
.\power-agent.exe install
```

Se crea un servicio de Windows (`power-agent`) y una regla de firewall para redes
privadas y de dominio. Si tu red está marcada como *Pública*, cámbiala a
*Privada*.

**Demás nodos: reutiliza el token**

```sh
# Copia el token del primer nodo, por ejemplo:
#   Linux:   /etc/power-agent.token
#   macOS:   /Library/Application Support/power-agent/token
#   Windows: C:\ProgramData\power-agent\token
sudo ./power-agent install --token-from ./token
```

También puedes pegarlo cuando lo pida; no se muestra en pantalla. Si usas el
ESP32, el token es `agent_token` en `esphome/secrets.yaml`.

### 3. Abrir el dashboard

En **ese mismo equipo**, abre <http://127.0.0.1:8770/> e inicia sesión.

Los demás nodos aparecen en unos 30 segundos. Para buscarlos ya, pulsa
*buscar ahora*.

### Usuario y contraseña del dashboard

Cada equipo tiene su propio usuario del dashboard. Para crearlo, o para
restablecer una contraseña olvidada:

```sh
sudo power-agent passwd                # pide usuario (por defecto, el actual) y la contraseña dos veces
sudo power-agent passwd --user ana     # además cambia el nombre de usuario
```

En Windows, ejecuta `power-agent.exe passwd` en una consola de administrador.

Cambiar la contraseña cierra todas las sesiones abiertas. Sin terminal
(scripts), `passwd` lee una sola línea de stdin:
`echo 'nueva-clave' | sudo power-agent passwd`.

Si la instalación se hizo sin terminal, no se creó el usuario. El dashboard
muestra entonces cómo crearlo, y no da acceso hasta que lo hagas.

### Actualizar o desinstalar

Para actualizar, vuelve a ejecutar `install` con el binario nuevo. Se conservan
el token, la lista de nodos conocidos y tus opciones.

```sh
sudo ./power-agent uninstall            # quita el servicio
sudo ./power-agent uninstall --purge    # además borra el token, el usuario del dashboard, las opciones y los nodos
```

## Opciones por nodo

Se pasan a `install`. Las guarda en un archivo de configuración (ver
[Puertos y archivos](#puertos-y-archivos)), y el servicio ejecuta
`power-agent run --config <archivo>`. Cada `install` conserva las opciones
guardadas y aplica encima las que pases. `--reset-options` vuelve a los valores
por defecto. También puedes editar el archivo a mano y reiniciar el servicio.

| Opción | Por defecto | Para qué |
|---|---|---|
| `--actions` | `shutdown,suspend` | Qué pueden pedirle **otros** nodos a este. |
| `--node-id` | hostname | Nombre en la red. El campo `agent:` del ESP32 se refiere a él. |
| `--dry-run` | no | Registra las órdenes de energía sin ejecutarlas. |
| `--lan-cidr` | — | Red adicional considerada LAN, por ejemplo `10.8.0.0/24`. Repetible; si la vuelves a pasar, reemplaza la lista completa. |
| `--auth-file` | ver [Puertos y archivos](#puertos-y-archivos) | Usuario y hash de la contraseña del dashboard (se crea con `passwd`). |
| `--no-auth` | no | Dashboard sin inicio de sesión. Solo para pruebas. |
| `--wol-keep` | no | Reactiva Wake-on-LAN al arrancar y si se desactiva. Lo pone `wol enable`. |
| `--log-file` | Linux: ninguno (journald); macOS y Windows: lo pone `install` | Archivo de log, rotado a 5 MiB (se guarda una copia `.1`). Vacío = solo stderr. |

```sh
sudo ./power-agent install --actions suspend    # laptop o Mac por Wi-Fi: solo suspender
sudo ./power-agent install --actions shutdown   # NAS detrás del relé del ESP32
sudo ./power-agent install                      # actualización posterior: conserva --actions
```

El archivo de configuración es JSON con los mismos nombres de opción:

```json
{ "actions": "suspend", "node-id": "mac-mini", "lan-cidr": ["10.8.0.0/24"] }
```

`power-agent run -h` muestra todas las opciones.

## Wake-on-LAN

El agente aprende la MAC de cada nodo mientras está online, y la guarda en disco
para poder despertarlo después. El equipo dormido debe tener WoL activado en su
tarjeta de red.

### Detectarlo y activarlo

`power-agent` revisa la tarjeta de red de cada equipo y te dice si soporta
Wake-on-LAN:

```sh
power-agent wol              # estado de cada interfaz física
sudo power-agent wol enable  # lo activa donde haya soporte
```

```text
Wake-on-LAN: SOPORTADO pero DESACTIVADO (activalo con 'power-agent wol enable')
  enp1s0f1       ethernet 98:28:a6:26:e1:7d soportado   desactivado
  wlp2s0         wifi     7c:76:35:8d:2d:72 soportado   desactivado  <- LAN
                 Wi-Fi: solo despierta desde suspension
```

- **Durante `install`**, el agente muestra este estado. Si WoL está soportado
  pero desactivado, pregunta si quieres activarlo. Si la tarjeta no lo soporta,
  avisa de que ese equipo no se podrá encender por red.
- **En el dashboard**, el botón *activar WoL* de tu propia fila lo activa.
- **Los demás nodos ven el resultado.** Cada agente anuncia su estado de WoL, y
  la lista de nodos muestra *WoL activado*, *WoL desactivado* o
  *sin soporte de WoL*.
- **Se mantiene activado.** Tras activarlo, el agente guarda `wol-keep` en sus
  opciones y lo vuelve a activar al arrancar, o si un reinicio del driver lo
  borra.

Qué revisa y qué cambia en cada sistema:

| Sistema | Revisa | Activa |
|---|---|---|
| Linux, Ethernet | flags WoL de `ethtool` (ioctl) y `device/power/wakeup` | paquete mágico en la tarjeta, permiso para despertar, y `802-3-ethernet.wake-on-lan magic` en los perfiles de NetworkManager |
| Linux, Wi-Fi | `iw phy … info` / `wowlan show` (necesita `iw`) | `iw phy … wowlan enable magic-packet`, y `wake-on-wlan magic` en el perfil activo de NetworkManager |
| macOS | `pmset -g cap` / `womp` | `pmset -a womp 1` |
| Windows | `Get-NetAdapterPowerManagement`, `powercfg /devicequery wake_armed`, Inicio rápido | `Set-NetAdapterPowerManagement -WakeOnMagicPacket Enabled` y `powercfg /deviceenablewake` |

La opción de la **BIOS/UEFI**, necesaria para despertar desde apagado, no se
puede leer desde el sistema operativo. Revísala a mano.

### Configuración manual y límites

| Sistema | Cómo | Despierta desde |
|---|---|---|
| Linux, Ethernet | `nmcli connection modify "<conexión>" 802-3-ethernet.wake-on-lan magic`, y WoL en la BIOS/UEFI | suspensión; apagado si la BIOS lo permite |
| Linux, Wi-Fi | `nmcli connection modify "<red>" 802-11-wireless.wake-on-wlan magic` (revisa el soporte WoWLAN con `iw phy`) | solo suspensión |
| macOS | `sudo pmset -a womp 1` (*Ajustes → Energía → Despertar para acceso a la red*) | solo suspensión; más fiable por Ethernet |
| Windows | *Administrador de dispositivos → adaptador de red → Administración de energía*: permitir que active el equipo; *Opciones avanzadas → Wake on Magic Packet*; WoL en la BIOS. Desactiva *Inicio rápido* para despertar desde apagado. | suspensión; apagado si la BIOS lo permite |

Los equipos que solo despiertan desde suspensión deben usar `--actions suspend`,
para que nadie los apague por error.

Para despertar una MAC desde la terminal: `power-agent wake AA:BB:CC:DD:EE:FF`.

## Temperaturas

El recuadro *temperaturas* agrupa los sensores en CPU, GPU, discos, placa, red y
batería. Cada barra se pone amarilla o roja en los límites propios del sensor
cuando los informa, o si no en valores por grupo (por ejemplo 50/60 °C para
discos y 75/90 °C para CPU).

| Fuente | Linux | macOS | Windows |
|---|---|---|---|
| CPU, placa, Wi-Fi, NVMe, GPU AMD/Intel/ARM | sensores del kernel (`/sys/class/hwmon`, zonas térmicas) | sensores SMC, si el sistema los expone | zonas térmicas ACPI (a menudo una sola, o ninguna) |
| Discos SATA/USB | `smartctl` de **smartmontools**, o el módulo `drivetemp` | `smartctl` (`brew install smartmontools`) | contadores de fiabilidad (`Get-StorageReliabilityCounter`), o `smartctl` |
| GPU NVIDIA | `nvidia-smi` | — | `nvidia-smi` |

Las temperaturas de los discos se leen cada 5 minutos con `smartctl -n standby`,
así que los discos dormidos de un NAS **no se despiertan**. Aparecen como
*en reposo*. En Windows, la temperatura de la CPU suele requerir herramientas
del fabricante; el agente muestra lo que expone el sistema.

## Seguridad

- **Inicio de sesión del dashboard.** La contraseña se guarda como
  PBKDF2-SHA256 con 600 000 iteraciones y salt aleatorio, en un archivo que solo
  pueden leer root o los Administradores. Al iniciar sesión se crea una cookie
  de sesión (`HttpOnly`, `SameSite=Strict`, 12 horas). Los intentos de inicio de
  sesión se limitan a 10 por minuto. `power-agent passwd` cierra todas las
  sesiones.
- **El dashboard y la API REST solo escuchan en `127.0.0.1:8770`.** No son
  accesibles desde la red. Se rechazan las peticiones cuyo `Host` no sea
  `127.0.0.1`, `localhost` o `[::1]` (esto bloquea el DNS rebinding). También se
  rechazan si el `Origin` no es el propio dashboard, si `Sec-Fetch-Site` es
  cruzado, o si una escritura no es `application/json`. Así, otras páginas
  abiertas en tu navegador no pueden enviar órdenes. Nunca se envían cabeceras
  CORS.
- **Entre nodos: solo LAN.** Se ignoran paquetes y conexiones desde fuera de tus
  redes locales privadas. Eso incluye Tailscale y otras VPN, los bridges de
  Docker e internet.
- **Descubrimiento (UDP 8766):** los paquetes van firmados con HMAC-SHA256, con
  una clave derivada del token. El token nunca viaja por UDP. Una respuesta solo
  se acepta si contesta a una consulta propia reciente y su IP firmada coincide
  con la IP real de origen.
- **API entre nodos (TCP 8765, `/v1/*`):** cada petición va firmada sobre el
  método, la ruta, el nodo destino, la hora (±60 s, mantén NTP activo) y el
  cuerpo, y lleva un nonce de un solo uso.
- **Compatibilidad con el ESP32:** `GET /health` (sin auth) y `POST /shutdown` con
  la cabecera `X-Token`. Ese token viaja en claro por la LAN, así que úsalo solo
  en tu red de casa.
- El token y la lista de nodos tienen permisos `600`. En Windows, su ACL solo
  permite a SYSTEM y a los Administradores.

## API REST local

Todas las rutas están en `http://127.0.0.1:8770` y necesitan una sesión: inicia
sesión una vez con `POST /api/login` y envía la cookie que devuelve. Envía los
`POST` y `DELETE` con `Content-Type: application/json`.

| Método y ruta | Cuerpo | Qué hace |
|---|---|---|
| `POST /api/login` | `{"user":"admin","password":"..."}` | inicia una sesión (cookie) |
| `POST /api/logout` | `{}` | cierra la sesión |
| `GET /api/auth` | | si existe un usuario y quién inició sesión (no necesita sesión) |
| `GET /api/wol[?refresh=1]` | | estado de Wake-on-LAN de este equipo, por interfaz |
| `POST /api/wol/enable` | `{}` | activa Wake-on-LAN en este equipo |
| `GET /api/nodes` | | este nodo y los conocidos (online, MAC, acciones) |
| `GET /api/stats[?node=ID]` | | métricas de este nodo o de otro agente |
| `POST /api/nodes/{id}/wake` | `{}` | Wake-on-LAN a la MAC aprendida del nodo |
| `POST /api/nodes/{id}/power` | `{"action":"shutdown"}` o `"suspend"` | apaga o suspende ese nodo (o este, con su propio id) |
| `POST /api/wake` | `{"mac":"aa:bb:cc:dd:ee:ff"}` | Wake-on-LAN a cualquier MAC |
| `POST /api/discover` | `{}` | busca nodos ya |
| `DELETE /api/nodes/{id}` | `{}` | olvida un nodo |

```sh
J='Content-Type: application/json'
curl -c /tmp/pa.jar -H "$J" -d '{"user":"admin","password":"tu-contraseña"}' http://127.0.0.1:8770/api/login
curl -b /tmp/pa.jar -H "$J" -d '{"action":"suspend"}' http://127.0.0.1:8770/api/nodes/mac-mini/power
```

## Puertos y archivos

| | Linux | macOS | Windows |
|---|---|---|---|
| Binario | `/usr/local/bin/power-agent` | `/usr/local/bin/power-agent` | `%ProgramFiles%\power-agent\power-agent.exe` |
| Token | `/etc/power-agent.token` | `/Library/Application Support/power-agent/token` | `%ProgramData%\power-agent\token` |
| Nodos conocidos | `/var/lib/power-agent/nodes.json` | `.../power-agent/nodes.json` | `%ProgramData%\power-agent\nodes.json` |
| Usuario del dashboard | `/etc/power-agent.auth` | `.../power-agent/auth` | `%ProgramData%\power-agent\auth` |
| Opciones | `/etc/power-agent.json` | `.../power-agent/config.json` | `%ProgramData%\power-agent\config.json` |
| Servicio | systemd `power-agent` | LaunchDaemon `com.power-control.agent` | servicio `power-agent` |
| Logs | `journalctl -u power-agent` | `/var/log/power-agent.log` (fallos graves: `power-agent.stderr.log`) | `%ProgramData%\power-agent\power-agent.log` |

Los puertos LAN son **8765/tcp** y **8766/udp**. El puerto **8770/tcp** es solo
de loopback. Con `ufw` en Linux, el instalador muestra los comandos para abrir
los puertos LAN.

## Problemas comunes

- **Olvidé la contraseña del dashboard.** Ejecuta `sudo power-agent passwd` en ese equipo.
- **No aparecen otros nodos.** Revisa que todos usen el mismo token, estén en la
  misma LAN y que el firewall permita 8765/tcp y 8766/udp. Mira los logs de la
  tabla anterior. Para más detalle, añade `"log-level": "debug"` al archivo de
  configuración y reinicia el servicio.
- **"unauthorized (reloj desfasado)":** los relojes de los dos nodos difieren más
  de 60 s. Activa NTP.
- **El botón *encender* está deshabilitado.** Aún no se conoce la MAC del nodo.
  Enciéndelo una vez con el agente corriendo, para que el agente la aprenda.
- **Encender no hace nada.** Ejecuta `power-agent wol` en ese equipo. WoL puede
  estar desactivado, no estar soportado, o solo despertar desde suspensión
  (Wi-Fi, Mac). Para despertar desde apagado, también debe estar activado en la
  BIOS.

## Desarrollo

```sh
cd agent
make test                  # go vet + go test -race
make build                 # binario para este sistema
make dist VERSION=v1.0.0   # todos los sistemas en dist/ + SHA256SUMS
./power-agent run --token-file /tmp/token --state-file /tmp/nodes.json --dry-run
```

Para publicar un release con los binarios, empuja una etiqueta `v*`:
`git tag v1.0.0 && git push origin v1.0.0`.

Estructura:

- `agent/`: código Go (`cmd/power-agent`, `internal/...`). El dashboard va
  embebido desde `internal/server/web`.
- `esphome/`: firmware del ESP32-S3 con relés y su componente `power_discovery`.
- `.github/workflows/`: CI (tests en Linux, macOS y Windows) y release.
