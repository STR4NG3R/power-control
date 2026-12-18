#!/usr/bin/env bash
# Instala / actualiza / desinstala el power-agent en una placa (NAS u Orange Pi).
#
# Uso (en la placa, desde la carpeta agent/ del repo):
#   sudo ./install.sh                      # instala o actualiza; pide el token si no existe
#   sudo ./install.sh --token-file RUTA    # toma el token de un archivo (luego borralo)
#   sudo ./install.sh --rotate-token       # reemplaza el token existente
#   sudo ./install.sh --dashboard-password # pone/cambia usuario y contrasena del dashboard
#   sudo ./install.sh --uninstall          # quita servicio, script y web (conserva token/auth)
#   sudo ./install.sh --uninstall --purge  # ademas borra token y auth del dashboard
#
# Destinos:
#   /usr/local/bin/power-agent.py          script (0755, root)
#   /usr/local/share/power-agent/web/      dashboard (http://IP:8765/)
#   /etc/systemd/system/power-agent.service
#   /etc/power-agent.token                 token de apagado (0600, root)
#   /etc/power-agent.dashboard             auth del dashboard, opcional (0600, root)
#   /etc/avahi/services/power-agent.service anuncio mDNS, solo si avahi esta instalado
# Puertos: 8765/tcp (HTTP) y 8766/udp (descubrimiento firmado).
#
# El token debe ser el mismo que "agent_token" en esphome/secrets.yaml.
# Nunca se imprime en pantalla.
#
# Variables solo para pruebas: PA_DESTDIR=/ruta (instala bajo esa raiz) y
# PA_NO_SYSTEMD=1 (no llama a systemctl ni a la verificacion de /health).
set -euo pipefail

readonly PORT=8765
readonly SRC_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
readonly DESTDIR="${PA_DESTDIR:-}"
readonly NO_SYSTEMD="${PA_NO_SYSTEMD:-0}"
readonly BIN="$DESTDIR/usr/local/bin/power-agent.py"
readonly UNIT="$DESTDIR/etc/systemd/system/power-agent.service"
readonly TOKEN="$DESTDIR/etc/power-agent.token"
readonly WEB="$DESTDIR/usr/local/share/power-agent/web"
readonly DASH_AUTH="$DESTDIR/etc/power-agent.dashboard"
readonly AVAHI_DIR="$DESTDIR/etc/avahi/services"
readonly AVAHI="$AVAHI_DIR/power-agent.service"
readonly UDP_PORT=8766

die()  { echo "ERROR: $*" >&2; exit 1; }
info() { echo "==> $*"; }
warn() { echo "AVISO: $*" >&2; }

usage() { awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"; exit "${1:-0}"; }

TOKEN_FILE=""
ROTATE=0
UNINSTALL=0
PURGE=0
DASH_PW=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --token-file)   [[ $# -ge 2 ]] || die "--token-file requiere una ruta"; TOKEN_FILE="$2"; shift 2 ;;
    --rotate-token) ROTATE=1; shift ;;
    --dashboard-password) DASH_PW=1; shift ;;
    --uninstall)    UNINSTALL=1; shift ;;
    --purge)        PURGE=1; shift ;;
    -h|--help)      usage 0 ;;
    *)              echo "Opcion desconocida: $1" >&2; usage 2 ;;
  esac
done
[[ $PURGE -eq 1 && $UNINSTALL -eq 0 ]] && die "--purge solo tiene sentido con --uninstall"

if [[ -z "$DESTDIR" && $EUID -ne 0 ]]; then
  die "ejecuta con sudo"
fi

systemctl_() { [[ "$NO_SYSTEMD" == "1" ]] || systemctl "$@"; }

# ---------------------------------------------------------------- desinstalar
if [[ $UNINSTALL -eq 1 ]]; then
  info "Deteniendo y deshabilitando el servicio"
  systemctl_ disable --now power-agent.service 2>/dev/null || true
  rm -f "$UNIT" "$BIN" "$AVAHI"
  rm -rf "$WEB"
  rmdir "$(dirname "$WEB")" 2>/dev/null || true
  systemctl_ daemon-reload
  if [[ $PURGE -eq 1 ]]; then
    rm -f "$TOKEN" "$DASH_AUTH"
    info "Token y auth del dashboard borrados"
  else
    [[ -e "$TOKEN" ]] && info "Token conservado en $TOKEN (usa --purge para borrarlo)"
    [[ -e "$DASH_AUTH" ]] && info "Auth del dashboard conservada en $DASH_AUTH"
  fi
  info "Desinstalado"
  exit 0
fi

# ---------------------------------------------------------------- comprobaciones
for f in power-agent.py power-agent.service power-agent.avahi.xml web/index.html web/app.js web/app.css; do
  [[ -f "$SRC_DIR/$f" ]] || die "falta $f junto a este script ($SRC_DIR)"
done

command -v python3 >/dev/null || die "falta python3"
python3 -c 'import sys; sys.exit(0 if sys.version_info >= (3, 7) else 1)' \
  || die "se requiere python3 >= 3.7"
# Comprobar sintaxis sin escribir __pycache__ (como root dejaria archivos de root en el repo).
python3 -c 'import sys; compile(open(sys.argv[1]).read(), sys.argv[1], "exec")' "$SRC_DIR/power-agent.py" \
  || die "power-agent.py no compila"

if [[ "$NO_SYSTEMD" != "1" ]] && command -v ss >/dev/null; then
  # Si algo distinto de nuestro servicio ocupa los puertos, abortar.
  if ! systemctl is-active --quiet power-agent.service; then
    ss -ltnH "sport = :$PORT" | grep -q . && die "el puerto $PORT/tcp ya esta en uso: $(ss -ltnpH "sport = :$PORT")"
    ss -lunH "sport = :$UDP_PORT" | grep -q . && die "el puerto $UDP_PORT/udp ya esta en uso: $(ss -lunpH "sport = :$UDP_PORT")"
  fi
fi

# ---------------------------------------------------------------- token
valid_token() { [[ ${#1} -ge 16 && "$1" != *[[:space:]]* ]]; }

write_token() {
  local t="$1"
  valid_token "$t" || die "token invalido: minimo 16 caracteres y sin espacios"
  mkdir -p "$(dirname "$TOKEN")"
  ( umask 077; printf '%s' "$t" > "$TOKEN.new" )
  [[ -z "$DESTDIR" ]] && chown root:root "$TOKEN.new"
  chmod 600 "$TOKEN.new"
  mv -f "$TOKEN.new" "$TOKEN"
}

if [[ ! -s "$TOKEN" || $ROTATE -eq 1 ]]; then
  if [[ -n "$TOKEN_FILE" ]]; then
    [[ -r "$TOKEN_FILE" ]] || die "no puedo leer $TOKEN_FILE"
    write_token "$(tr -d '\r\n' < "$TOKEN_FILE")"
    info "Token instalado desde $TOKEN_FILE (borralo si era temporal)"
  else
    [[ -r /dev/tty ]] || die "sin terminal: usa --token-file"
    printf 'Pega el token (el mismo de agent_token en secrets.yaml); no se mostrara: ' > /dev/tty
    IFS= read -rs tok < /dev/tty
    printf '\n' > /dev/tty
    write_token "$tok"
    unset tok
    info "Token instalado"
  fi
else
  info "Token existente conservado ($TOKEN); usa --rotate-token para cambiarlo"
  chmod 600 "$TOKEN"
fi

# ---------------------------------------------------------------- archivos
info "Instalando $BIN, $WEB y $UNIT"
install -D -m 0755 "$SRC_DIR/power-agent.py" "$BIN"
install -D -m 0644 "$SRC_DIR/power-agent.service" "$UNIT"
for f in index.html app.js app.css; do
  install -D -m 0644 "$SRC_DIR/web/$f" "$WEB/$f"
done
# Anuncio mDNS solo si avahi esta instalado (no lo instalamos nosotros).
if [[ -d "$AVAHI_DIR" ]]; then
  install -m 0644 "$SRC_DIR/power-agent.avahi.xml" "$AVAHI"
  info "Anuncio mDNS instalado en $AVAHI (avahi lo recarga solo)"
fi

# ---------------------------------------------------------------- auth del dashboard
if [[ $DASH_PW -eq 1 ]]; then
  [[ -r /dev/tty ]] || die "--dashboard-password necesita una terminal"
  printf 'Usuario del dashboard: ' > /dev/tty
  IFS= read -r duser < /dev/tty
  printf 'Contrasena (min. 8, no se mostrara): ' > /dev/tty
  IFS= read -rs dpass < /dev/tty
  printf '\nRepitela: ' > /dev/tty
  IFS= read -rs dpass2 < /dev/tty
  printf '\n' > /dev/tty
  [[ "$dpass" == "$dpass2" ]] || die "las contrasenas no coinciden"
  # La contrasena va por stdin (no por argumentos, que se ven en ps).
  line="$(printf '%s\n' "$dpass" | python3 "$SRC_DIR/power-agent.py" --make-dashboard-auth "$duser")" \
    || die "no se pudo generar la auth del dashboard"
  unset dpass dpass2
  mkdir -p "$(dirname "$DASH_AUTH")"
  ( umask 077; printf '%s\n' "$line" > "$DASH_AUTH.new" )
  [[ -z "$DESTDIR" ]] && chown root:root "$DASH_AUTH.new"
  chmod 600 "$DASH_AUTH.new"
  mv -f "$DASH_AUTH.new" "$DASH_AUTH"
  unset line
  info "Auth del dashboard guardada (usuario: $duser)"
elif [[ ! -e "$DASH_AUTH" ]]; then
  warn "el dashboard quedara SIN contrasena; ponle una con: sudo $0 --dashboard-password"
fi

# ---------------------------------------------------------------- servicio
systemctl_ daemon-reload
systemctl_ enable power-agent.service >/dev/null
systemctl_ restart power-agent.service

if [[ "$NO_SYSTEMD" != "1" ]]; then
  info "Verificando http://127.0.0.1:$PORT/health"
  ok=0
  for _ in $(seq 1 10); do
    if python3 - "$PORT" <<'PY' 2>/dev/null
import sys, urllib.request
with urllib.request.urlopen(f"http://127.0.0.1:{sys.argv[1]}/health", timeout=2) as r:
    sys.exit(0 if r.status == 200 else 1)
PY
    then ok=1; break; fi
    sleep 1
  done
  if [[ $ok -ne 1 ]]; then
    systemctl --no-pager status power-agent.service || true
    die "el agente no responde en /health"
  fi
  info "power-agent activo y respondiendo"
  info "Dashboard: http://$(hostname -I 2>/dev/null | awk '{print $1}'):$PORT/"

  if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q "Status: active"; then
    warn "ufw esta activo: permite el puerto $PORT/tcp y $UDP_PORT/udp desde la IP del ESP32, p. ej.:"
    warn "  sudo ufw allow from <IP_ESP32> to any port $PORT proto tcp"
    warn "  sudo ufw allow from <IP_ESP32> to any port $UDP_PORT proto udp"
    warn "y, para que los agentes se vean entre si, $UDP_PORT/udp desde las IP de las otras placas."
  fi
fi

info "Listo"
