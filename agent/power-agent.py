#!/usr/bin/env python3
"""power-agent: endpoint de apagado para el ESP32 + dashboard de sistema + descubrimiento.

Rutas HTTP:
  GET  /health                200 "ok" (sin autenticacion; lo consulta el ESP32)
  POST /shutdown              apaga el sistema; requiere cabecera X-Token
  GET  /  /app.js  /app.css   dashboard estilo bashtop       } autenticacion basica
  GET  /api/stats             metricas del sistema en JSON   } opcional
  GET  /api/nodes             nodos descubiertos (agentes y ESP32)

Descubrimiento UDP (puerto 8766 por defecto), todos los paquetes firmados:
  "PA1 <hmac_hex> <json>"   hmac = HMAC-SHA256(k, json),  k = HMAC-SHA256(token, DISCOVERY_CONTEXT)
  consulta  {"t":"q","n":<nonce 32 hex>,"from":<id>}       -> broadcast
  respuesta {"t":"r","n":<nonce>,"role":"agent"|"controller","id","ip","port","model",["relays"]}
            -> unicast al origen; solo se acepta si el nonce es nuestro (<10 s), la firma es
               valida y "ip" coincide con la IP de origen del paquete.

Solo biblioteca estandar; las metricas se leen de /proc y /sys.

Autenticacion del dashboard: si existe --dashboard-auth-file (chmod 600) se exige
usuario/contrasena. Generar su contenido con:
    power-agent.py --make-dashboard-auth USUARIO   (lee la contrasena por stdin)
"""
import argparse
import base64
import glob
import hashlib
import hmac
import ipaddress
import json
import logging
import os
import pwd
import re
import secrets
import select
import socket
import stat
import subprocess
import sys
import threading
import time
from functools import lru_cache
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

LOG = logging.getLogger("power-agent")

CLK_TCK = os.sysconf("SC_CLK_TCK")
PAGE_SIZE = os.sysconf("SC_PAGE_SIZE")
REAL_FS = {"ext2", "ext3", "ext4", "btrfs", "xfs", "vfat", "exfat", "f2fs", "zfs", "ntfs", "ntfs3", "fuseblk"}
SKIP_IFACES = ("lo", "veth", "br-", "docker", "virbr")
PBKDF2_ITERS = 200_000


# --------------------------------------------------------------------------- lectura de /proc y /sys
def _read(path):
    try:
        with open(path) as f:
            return f.read().strip()
    except OSError:
        return None


def _int(text):
    try:
        return int(text)
    except (TypeError, ValueError):
        return None


def _unescape_mount(path):
    return re.sub(r"\\([0-7]{3})", lambda m: chr(int(m.group(1), 8)), path)


@lru_cache(maxsize=256)
def _username(uid):
    try:
        return pwd.getpwuid(uid).pw_name
    except KeyError:
        return str(uid)


def static_info():
    model = _read("/proc/device-tree/model")
    osname = None
    for line in (_read("/etc/os-release") or "").splitlines():
        if line.startswith("PRETTY_NAME="):
            osname = line.split("=", 1)[1].strip().strip('"')
    uname = os.uname()
    return {
        "hostname": socket.gethostname(),
        "model": model.replace("\x00", "").strip() if model else None,
        "os": osname,
        "kernel": uname.release,
        "arch": uname.machine,
        "cpus": os.cpu_count(),
    }


def read_cpu_times():
    out = {}
    with open("/proc/stat") as f:
        for line in f:
            if not line.startswith("cpu"):
                break
            parts = line.split()
            vals = [int(x) for x in parts[1:9]]  # user nice system idle iowait irq softirq steal
            out[parts[0]] = (sum(vals), vals[3] + vals[4])
    return out


def read_cpufreq():
    base = "/sys/devices/system/cpu/cpufreq"
    out = []
    for p in sorted(glob.glob(base + "/policy*")):
        cur = _int(_read(p + "/scaling_cur_freq"))
        mx = _int(_read(p + "/cpuinfo_max_freq"))
        out.append({
            "policy": os.path.basename(p),
            "cpus": _read(p + "/related_cpus"),
            "governor": _read(p + "/scaling_governor"),
            "cur_mhz": cur // 1000 if cur else None,
            "max_mhz": mx // 1000 if mx else None,
        })
    return out


def read_meminfo():
    info = {}
    with open("/proc/meminfo") as f:
        for line in f:
            key, rest = line.split(":", 1)
            info[key] = int(rest.split()[0]) * 1024
    total = info.get("MemTotal", 0)
    avail = info.get("MemAvailable", 0)
    swap_t = info.get("SwapTotal", 0)
    swap_f = info.get("SwapFree", 0)
    return {
        "total": total,
        "used": total - avail,
        "available": avail,
        "cached": info.get("Cached", 0) + info.get("Buffers", 0),
        "swap_total": swap_t,
        "swap_used": swap_t - swap_f,
    }


def read_temps():
    out = []
    for z in sorted(glob.glob("/sys/class/thermal/thermal_zone*")):
        t, name = _int(_read(z + "/temp")), _read(z + "/type")
        if t is not None and name:
            out.append({"name": name, "c": round(t / 1000, 1)})
    for h in sorted(glob.glob("/sys/class/hwmon/hwmon*")):
        if _read(h + "/name") == "nvme":
            t = _int(_read(h + "/temp1_input"))
            dev = os.path.basename(os.path.realpath(h + "/device"))
            if t is not None:
                out.append({"name": dev, "c": round(t / 1000, 1)})
    return out


def read_net():
    out = {}
    with open("/proc/net/dev") as f:
        for line in f.readlines()[2:]:
            name, data = line.split(":", 1)
            name = name.strip()
            if name.startswith(SKIP_IFACES):
                continue
            v = data.split()
            out[name] = (int(v[0]), int(v[8]))
    return out


def read_diskstats():
    out = {}
    with open("/proc/diskstats") as f:
        for line in f:
            v = line.split()
            name = v[2]
            # Solo discos completos (no particiones), sin dispositivos virtuales.
            if not os.path.exists("/sys/block/" + name):
                continue
            if name.startswith(("loop", "ram", "zram")) or "boot" in name:
                continue
            out[name] = (int(v[5]) * 512, int(v[9]) * 512)
    return out


def read_mounts():
    seen, out = set(), []
    with open("/proc/mounts") as f:
        for line in f:
            dev, mnt, fs = line.split()[:3]
            if fs not in REAL_FS or not dev.startswith("/dev/") or dev in seen:
                continue
            seen.add(dev)
            mnt = _unescape_mount(mnt)
            try:
                st = os.statvfs(mnt)
            except OSError:
                continue
            total = st.f_blocks * st.f_frsize
            if not total:
                continue
            out.append({
                "device": dev,
                "mount": mnt,
                "fs": fs,
                "total": total,
                "used": (st.f_blocks - st.f_bfree) * st.f_frsize,
                "free": st.f_bavail * st.f_frsize,
            })
    return out


def read_procs():
    out = {}
    for pid in os.listdir("/proc"):
        if not pid.isdigit():
            continue
        try:
            with open(f"/proc/{pid}/stat") as f:
                raw = f.read()
            uid = os.stat(f"/proc/{pid}").st_uid
        except OSError:
            continue  # el proceso termino mientras leiamos
        r = raw.rfind(")")
        comm = raw[raw.find("(") + 1:r]
        fields = raw[r + 2:].split()  # fields[0] = campo 3 (state) de proc(5)
        out[int(pid)] = (comm, int(fields[11]) + int(fields[12]), int(fields[21]) * PAGE_SIZE, uid, fields[0])
    return out


def read_power():
    out = []
    for p in sorted(glob.glob("/sys/class/power_supply/*")):
        v = _int(_read(p + "/voltage_now"))
        if v:
            out.append({"name": os.path.basename(p), "volts": round(v / 1e6, 2)})
    return out


# --------------------------------------------------------------------------- muestreo en segundo plano
class Collector:
    """Muestrea el sistema cada `interval` s y guarda la ultima instantanea."""

    def __init__(self, interval=2.0, top_n=12):
        self.interval = interval
        self.top_n = top_n
        self.static = static_info()
        self._lock = threading.Lock()
        self._snapshot = {}
        self._prev = None  # (t, cpu, net, disk, procs)

    def start(self):
        threading.Thread(target=self._loop, name="collector", daemon=True).start()

    def snapshot(self):
        with self._lock:
            return self._snapshot

    def _loop(self):
        while True:
            try:
                snap = self._sample()
                with self._lock:
                    self._snapshot = snap
            except Exception:  # nunca tumbar el agente por una metrica
                LOG.exception("error al muestrear")
            time.sleep(self.interval)

    def _sample(self):
        now = time.monotonic()
        cpu, net, disk, procs = read_cpu_times(), read_net(), read_diskstats(), read_procs()
        mem = read_meminfo()
        prev = self._prev
        dt = (now - prev[0]) if prev else None

        def rate(cur, old):
            return max(0.0, (cur - old) / dt) if dt else 0.0

        cpu_pct = {}
        for name, (tot, idle) in cpu.items():
            ptot, pidle = prev[1].get(name, (tot, idle)) if prev else (tot, idle)
            d = tot - ptot
            cpu_pct[name] = round(100.0 * (d - (idle - pidle)) / d, 1) if d > 0 else 0.0
        cores = [cpu_pct[k] for k in sorted((k for k in cpu_pct if k != "cpu"), key=lambda k: int(k[3:]))]

        net_out = []
        for name, (rx, tx) in sorted(net.items()):
            prx, ptx = prev[2].get(name, (rx, tx)) if prev else (rx, tx)
            net_out.append({
                "name": name,
                "state": _read(f"/sys/class/net/{name}/operstate"),
                "rx_bps": rate(rx, prx),
                "tx_bps": rate(tx, ptx),
                "rx_total": rx,
                "tx_total": tx,
            })

        io_out = []
        for name, (rd, wr) in sorted(disk.items()):
            prd, pwr = prev[3].get(name, (rd, wr)) if prev else (rd, wr)
            io_out.append({"name": name, "read_bps": rate(rd, prd), "write_bps": rate(wr, pwr)})

        top = []
        for pid, (comm, ticks, rss, uid, state) in procs.items():
            old = prev[4].get(pid) if prev else None
            cpu_p = ((ticks - old[1]) / CLK_TCK / dt * 100.0) if (old and old[0] == comm and dt) else 0.0
            top.append({
                "pid": pid,
                "name": comm,
                "user": _username(uid),
                "state": state,
                "cpu": round(max(0.0, cpu_p), 1),
                "rss": rss,
                "mem": round(100.0 * rss / mem["total"], 1) if mem["total"] else 0.0,
            })
        top.sort(key=lambda p: (p["cpu"], p["rss"]), reverse=True)

        self._prev = (now, cpu, net, disk, procs)
        uptime = _read("/proc/uptime")
        return {
            "time": time.time(),
            "interval": self.interval,
            "static": self.static,
            "uptime_s": float(uptime.split()[0]) if uptime else None,
            "load": list(os.getloadavg()),
            "cpu": {"total": cpu_pct.get("cpu", 0.0), "cores": cores},
            "cpufreq": read_cpufreq(),
            "memory": mem,
            "temps": read_temps(),
            "net": net_out,
            "disks": read_mounts(),
            "diskio": io_out,
            "power": read_power(),
            "procs": {"count": len(procs), "top": top[: self.top_n]},
        }


# --------------------------------------------------------------------------- descubrimiento UDP
DISCOVERY_CONTEXT = b"power-agent/discovery/v1"
MAGIC = b"PA1"
MAX_PACKET = 1024
NONCE_RE = re.compile(r"^[0-9a-f]{32}$")
ID_RE = re.compile(r"^[A-Za-z0-9._-]{1,63}$")
NAME_RE = re.compile(r"^[A-Za-z0-9._ -]{1,32}$")
PENDING_TTL = 10.0       # s que esperamos respuestas a una consulta propia
SEEN_TTL = 120.0         # s que recordamos nonces de consultas ajenas (anti-replay)
PEER_FORGET = 600.0      # s tras los que un nodo desaparece de la lista
RATE_WINDOW, RATE_MAX = 10.0, 10   # respuestas maximas por IP de origen y ventana


def discovery_key(token):
    """Clave derivada: no se usa el token de apagado directamente en UDP."""
    return hmac.new(token, DISCOVERY_CONTEXT, hashlib.sha256).digest()


def pack_msg(key, obj):
    body = json.dumps(obj, separators=(",", ":"), ensure_ascii=True).encode()
    mac = hmac.new(key, body, hashlib.sha256).hexdigest().encode()
    return MAGIC + b" " + mac + b" " + body


def unpack_msg(key, data):
    """Devuelve el dict si la firma es valida; None en cualquier otro caso."""
    if len(data) > MAX_PACKET:
        return None
    parts = data.split(b" ", 2)
    if len(parts) != 3 or parts[0] != MAGIC or len(parts[1]) != 64:
        return None
    expected = hmac.new(key, parts[2], hashlib.sha256).hexdigest().encode()
    if not hmac.compare_digest(expected, parts[1].lower()):
        return None
    try:
        obj = json.loads(parts[2])
    except ValueError:
        return None
    return obj if isinstance(obj, dict) else None


def local_ip_for(dst):
    """IP local que usa el sistema para llegar a `dst` (sin enviar nada)."""
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    try:
        s.connect((dst, 9))
        return s.getsockname()[0]
    finally:
        s.close()


def broadcast_addrs():
    """Broadcast dirigido de cada interfaz IPv4 activa (sin docker/bridges/tailscale)."""
    try:
        out = subprocess.run(["ip", "-j", "-4", "addr", "show", "up"], capture_output=True,
                             text=True, timeout=3, check=True).stdout
        addrs = []
        for iface in json.loads(out):
            name = iface.get("ifname", "")
            if name.startswith(SKIP_IFACES) or name.startswith("tailscale"):
                continue
            for a in iface.get("addr_info", []):
                b = a.get("broadcast")
                if b and b not in addrs:
                    addrs.append(b)
        if addrs:
            return addrs
    except (OSError, ValueError, subprocess.SubprocessError):
        pass
    return ["255.255.255.255"]


def _clean_text(value, limit=64):
    if not isinstance(value, str):
        return None
    value = "".join(ch for ch in value if ch.isprintable())[:limit].strip()
    return value or None


class Discovery:
    """Responde consultas firmadas y descubre a otros agentes y al ESP32."""

    def __init__(self, key, node_id, http_port, model, port=8766, broadcast_port=None,
                 interval=30.0, bcast_override=None):
        self.key = key
        self.node_id = node_id
        self.http_port = http_port
        self.model = model
        self.port = port
        self.broadcast_port = broadcast_port or port
        self.interval = interval
        self.bcast_override = bcast_override
        self.sock = None
        self._lock = threading.Lock()
        self._peers = {}       # id -> dict
        self._pending = {}     # nonce -> t envio
        self._seen = {}        # nonce ajeno -> t
        self._rate = {}        # ip -> [t ventana, cuenta]

    def start(self):
        s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        s.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1)
        s.bind(("0.0.0.0", self.port))
        s.setblocking(False)
        self.sock = s
        threading.Thread(target=self._loop, name="discovery", daemon=True).start()
        LOG.info("descubrimiento UDP en :%d (id=%s, broadcast a :%d cada %.0fs)",
                 self.port, self.node_id, self.broadcast_port, self.interval)

    # -- API para el handler HTTP
    def nodes(self):
        now = time.monotonic()
        with self._lock:
            out = []
            for p in self._peers.values():
                age = now - p["last_seen"]
                out.append({**{k: v for k, v in p.items() if k != "last_seen"},
                            "age_s": round(age, 1), "online": age < self.interval * 2.5})
        out.sort(key=lambda n: (n["role"] != "controller", n["id"]))
        return out

    # -- bucle
    def _loop(self):
        next_query = 0.0
        while True:
            now = time.monotonic()
            if now >= next_query:
                try:
                    self._send_query()
                except OSError as e:
                    LOG.warning("no se pudo enviar la consulta de descubrimiento: %s", e)
                next_query = now + self.interval
                self._expire(now)
            try:
                ready, _, _ = select.select([self.sock], [], [], max(0.1, next_query - time.monotonic()))
            except OSError:
                time.sleep(1)
                continue
            if not ready:
                continue
            while True:
                try:
                    data, (src, sport) = self.sock.recvfrom(MAX_PACKET + 1)
                except BlockingIOError:
                    break
                except OSError as e:
                    LOG.debug("recvfrom: %s", e)
                    break
                try:
                    self._handle(data, src, sport)
                except Exception:  # un paquete raro no debe tumbar el hilo
                    LOG.exception("error procesando paquete de %s", src)

    def _send_query(self):
        nonce = secrets.token_hex(16)
        with self._lock:
            self._pending[nonce] = time.monotonic()
        pkt = pack_msg(self.key, {"t": "q", "n": nonce, "from": self.node_id})
        for addr in (self.bcast_override or broadcast_addrs()):
            self.sock.sendto(pkt, (addr, self.broadcast_port))

    def _expire(self, now):
        with self._lock:
            self._pending = {n: t for n, t in self._pending.items() if now - t < PENDING_TTL}
            self._seen = {n: t for n, t in self._seen.items() if now - t < SEEN_TTL}
            self._rate = {ip: w for ip, w in self._rate.items() if now - w[0] < RATE_WINDOW}
            self._peers = {i: p for i, p in self._peers.items() if now - p["last_seen"] < PEER_FORGET}

    def _rate_ok(self, src, now):
        w = self._rate.get(src)
        if w is None or now - w[0] >= RATE_WINDOW:
            self._rate[src] = [now, 1]
            return True
        w[1] += 1
        return w[1] <= RATE_MAX

    def _handle(self, data, src, sport):
        msg = unpack_msg(self.key, data)
        if msg is None:
            LOG.debug("paquete descartado (sin firma valida) de %s", src)
            return
        now = time.monotonic()
        nonce = msg.get("n")
        if not isinstance(nonce, str) or not NONCE_RE.match(nonce):
            return
        if msg.get("t") == "q":
            self._on_query(msg, nonce, src, sport, now)
        elif msg.get("t") == "r":
            self._on_response(msg, nonce, src, now)

    def _on_query(self, msg, nonce, src, sport, now):
        if msg.get("from") == self.node_id:
            return  # nuestro propio broadcast
        with self._lock:
            if nonce in self._seen or len(self._seen) > 1024:
                return  # replay (o inundacion)
            self._seen[nonce] = now
            if not self._rate_ok(src, now):
                return
        reply = {"t": "r", "n": nonce, "role": "agent", "id": self.node_id,
                 "ip": local_ip_for(src), "port": self.http_port, "model": self.model}
        self.sock.sendto(pack_msg(self.key, reply), (src, sport))

    def _on_response(self, msg, nonce, src, now):
        with self._lock:
            sent = self._pending.get(nonce)
        if sent is None or now - sent >= PENDING_TTL:
            return  # no es respuesta a una consulta nuestra reciente
        node_id, ip, port, role = msg.get("id"), msg.get("ip"), msg.get("port"), msg.get("role")
        if not isinstance(node_id, str) or not ID_RE.match(node_id) or node_id == self.node_id:
            return
        if role not in ("agent", "controller"):
            return
        try:
            if ip != src or not isinstance(ipaddress.ip_address(ip), ipaddress.IPv4Address):
                return  # la IP firmada debe ser la IP real de origen
        except ValueError:
            return
        if not isinstance(port, int) or isinstance(port, bool) or not 1 <= port <= 65535:
            return
        node = {"id": node_id, "role": role, "ip": ip, "port": port,
                "model": _clean_text(msg.get("model")), "last_seen": now}
        relays = msg.get("relays")
        if role == "controller" and isinstance(relays, list):
            clean = []
            for r in relays[:8]:
                if (isinstance(r, dict) and isinstance(r.get("name"), str) and NAME_RE.match(r["name"])
                        and isinstance(r.get("agent"), str) and ID_RE.match(r["agent"])
                        and isinstance(r.get("on"), bool)):
                    clean.append({"name": r["name"], "agent": r["agent"], "on": r["on"]})
            node["relays"] = clean
        with self._lock:
            is_new = node_id not in self._peers
            self._peers[node_id] = node
        if is_new:
            LOG.info("nodo descubierto: %s (%s) en %s:%d", node_id, role, ip, port)


# --------------------------------------------------------------------------- autenticacion
def _check_private(path):
    if os.stat(path).st_mode & (stat.S_IRWXG | stat.S_IRWXO):
        sys.exit(f"{path} debe ser chmod 600 (ahora permite acceso a grupo/otros)")


def load_token(path):
    _check_private(path)
    with open(path, "rb") as f:
        token = f.read().strip()
    if len(token) < 16:
        sys.exit("el token debe tener al menos 16 caracteres")
    return token


def make_auth_line(user, password):
    salt = secrets.token_bytes(16)
    digest = hashlib.pbkdf2_hmac("sha256", password.encode(), salt, PBKDF2_ITERS)
    return f"{user}:pbkdf2_sha256${PBKDF2_ITERS}${salt.hex()}${digest.hex()}"


def load_dashboard_auth(path):
    """Devuelve (usuario, iters, salt, hash) o None si no hay archivo."""
    if not path or not os.path.exists(path):
        return None
    _check_private(path)
    line = _read(path) or ""
    try:
        user, spec = line.split(":", 1)
        algo, iters, salt, digest = spec.split("$")
        if algo != "pbkdf2_sha256" or not user:
            raise ValueError
        return user, int(iters), bytes.fromhex(salt), bytes.fromhex(digest)
    except ValueError:
        sys.exit(f"{path} tiene un formato invalido; regeneralo con --make-dashboard-auth")


# --------------------------------------------------------------------------- HTTP
SECURITY_HEADERS = {
    "X-Content-Type-Options": "nosniff",
    "X-Frame-Options": "DENY",
    "Referrer-Policy": "no-referrer",
    "Content-Security-Policy": "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'",
    "Cache-Control": "no-store",
}
WEB_FILES = {
    "/": ("index.html", "text/html; charset=utf-8"),
    "/app.js": ("app.js", "text/javascript; charset=utf-8"),
    "/app.css": ("app.css", "text/css; charset=utf-8"),
}


class Handler(BaseHTTPRequestHandler):
    token: bytes = b""
    dry_run = False
    auth = None          # (user, iters, salt, hash) o None
    web = {}             # ruta -> (bytes, content-type)
    collector = None
    discovery = None
    _lock = threading.Lock()
    _scheduled = False

    def _send(self, code, body=b"", ctype="text/plain; charset=utf-8", extra=None):
        if isinstance(body, str):
            body = (body + "\n").encode()
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        for k, v in {**SECURITY_HEADERS, **(extra or {})}.items():
            self.send_header(k, v)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def _authorized(self):
        if self.auth is None:
            return True
        user, iters, salt, digest = self.auth
        header = self.headers.get("Authorization", "")
        if header.startswith("Basic "):
            try:
                u, _, p = base64.b64decode(header[6:], validate=True).decode().partition(":")
            except (ValueError, UnicodeDecodeError):
                u, p = "", ""
            calc = hashlib.pbkdf2_hmac("sha256", p.encode(), salt, iters)
            # Comparar ambos siempre, para no filtrar por tiempo cual fallo.
            ok_user = hmac.compare_digest(u.encode(), user.encode())
            ok_pass = hmac.compare_digest(calc, digest)
            if ok_user and ok_pass:
                return True
        self._send(401, "unauthorized", extra={"WWW-Authenticate": 'Basic realm="power-agent", charset="UTF-8"'})
        return False

    def do_HEAD(self):  # noqa: N802
        self.do_GET()

    def do_GET(self):  # noqa: N802
        path = self.path.split("?", 1)[0]
        if path == "/health":
            self._send(200, "ok")
            return
        if path == "/api/stats":
            if not self._authorized():
                return
            body = json.dumps(self.collector.snapshot(), separators=(",", ":")).encode()
            self._send(200, body, "application/json")
            return
        if path == "/api/nodes":
            if not self._authorized():
                return
            d = self.discovery
            payload = {
                "self": {"id": d.node_id if d else socket.gethostname(), "role": "agent",
                         "port": d.http_port if d else None, "model": self.collector.static.get("model")},
                "discovery": bool(d),
                "nodes": d.nodes() if d else [],
            }
            self._send(200, json.dumps(payload, separators=(",", ":")).encode(), "application/json")
            return
        if path in self.web:
            if not self._authorized():
                return
            body, ctype = self.web[path]
            self._send(200, body, ctype)
            return
        self._send(404, "not found")

    def do_POST(self):  # noqa: N802
        if self.path != "/shutdown":
            self._send(404, "not found")
            return
        sent = self.headers.get("X-Token", "").encode()
        if not hmac.compare_digest(sent, self.token):
            LOG.warning("token invalido desde %s", self.client_address[0])
            self._send(403, "forbidden")
            return
        cls = type(self)
        with cls._lock:
            if cls._scheduled:
                self._send(200, "shutdown already scheduled")
                return
            cls._scheduled = True
        LOG.warning("apagado solicitado por %s", self.client_address[0])
        self._send(200, "shutting down")
        threading.Timer(2.0, cls._poweroff).start()

    @classmethod
    def _poweroff(cls):
        if cls.dry_run:
            LOG.warning("DRY-RUN: aqui se ejecutaria 'sync' y 'systemctl poweroff'")
            with cls._lock:
                cls._scheduled = False
            return
        subprocess.run(["sync"], check=False)
        subprocess.run(["systemctl", "poweroff"], check=False)

    def log_message(self, fmt, *args):
        LOG.debug("%s - " + fmt, self.client_address[0], *args)


def load_web(web_dir):
    files = {}
    for route, (name, ctype) in WEB_FILES.items():
        try:
            with open(os.path.join(web_dir, name), "rb") as f:
                files[route] = (f.read(), ctype)
        except OSError as e:
            LOG.warning("dashboard deshabilitado: no puedo leer %s (%s)", name, e)
            return {}
    return files


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--bind", default="0.0.0.0")
    ap.add_argument("--port", type=int, default=8765)
    ap.add_argument("--token-file")
    ap.add_argument("--dashboard-auth-file", help="archivo usuario:hash (chmod 600); si no existe, dashboard sin auth")
    ap.add_argument("--web-dir", default="/usr/local/share/power-agent/web")
    ap.add_argument("--interval", type=float, default=2.0, help="segundos entre muestras")
    ap.add_argument("--node-id", help="nombre del nodo en el descubrimiento (por defecto, el hostname)")
    ap.add_argument("--no-discovery", action="store_true", help="desactiva el descubrimiento UDP")
    ap.add_argument("--discovery-port", type=int, default=8766)
    ap.add_argument("--discovery-broadcast-port", type=int,
                    help="puerto destino de las consultas (por defecto = --discovery-port; util en pruebas)")
    ap.add_argument("--discovery-interval", type=float, default=30.0)
    ap.add_argument("--discovery-broadcast", action="append", metavar="IP",
                    help="direccion de broadcast/unicast a consultar (repetible); por defecto, las de cada interfaz")
    ap.add_argument("--dry-run", action="store_true", help="no apaga, solo registra")
    ap.add_argument("--make-dashboard-auth", metavar="USUARIO",
                    help="imprime la linea de auth para USUARIO (contrasena por stdin) y sale")
    args = ap.parse_args()

    if args.make_dashboard_auth:
        password = sys.stdin.readline().rstrip("\n")
        if len(password) < 8:
            sys.exit("la contrasena debe tener al menos 8 caracteres")
        if ":" in args.make_dashboard_auth:
            sys.exit("el usuario no puede contener ':'")
        print(make_auth_line(args.make_dashboard_auth, password))
        return
    if not args.token_file:
        ap.error("--token-file es obligatorio")

    logging.basicConfig(level=logging.INFO, format="%(name)s: %(message)s")
    Handler.token = load_token(args.token_file)
    Handler.dry_run = args.dry_run
    Handler.auth = load_dashboard_auth(args.dashboard_auth_file)
    Handler.web = load_web(args.web_dir)
    Handler.collector = Collector(interval=max(0.5, args.interval))
    Handler.collector.start()
    if Handler.web and Handler.auth is None:
        LOG.warning("dashboard SIN autenticacion (crea %s para protegerlo)", args.dashboard_auth_file)

    if not args.no_discovery:
        node_id = args.node_id or socket.gethostname()
        if not ID_RE.match(node_id):
            sys.exit(f"--node-id invalido: {node_id!r} (solo letras, numeros, '.', '_' y '-', max. 63)")
        Handler.discovery = Discovery(
            discovery_key(Handler.token), node_id, args.port, Handler.collector.static.get("model"),
            port=args.discovery_port, broadcast_port=args.discovery_broadcast_port,
            interval=max(5.0, args.discovery_interval), bcast_override=args.discovery_broadcast)
        Handler.discovery.start()

    srv = ThreadingHTTPServer((args.bind, args.port), Handler)
    srv.daemon_threads = True
    LOG.info("escuchando en %s:%d (dry_run=%s, dashboard=%s)", args.bind, args.port, args.dry_run,
             "si" if Handler.web else "no")
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass


if __name__ == "__main__":
    main()
