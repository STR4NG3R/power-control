#!/bin/sh
# Instalador de power-agent para Linux y macOS.
#
#   curl -fsSL https://raw.githubusercontent.com/STR4NG3R/power-control/main/install.sh | sh
#
# Opciones de "power-agent install" despues de "sh -s --":
#   curl -fsSL .../install.sh | sh -s -- --actions suspend
#
# Variables:
#   POWER_AGENT_VERSION=v1.0.0   version concreta (por defecto, la ultima)
#   POWER_AGENT_NO_INSTALL=1     solo descarga y verifica; imprime la ruta del binario
#
# Descarga el binario del release de GitHub, comprueba su SHA256 y ejecuta
# "power-agent install" con sudo. Las preguntas (usuario del dashboard, token,
# Wake-on-LAN) se leen de la terminal, no de la tuberia.
set -eu

REPO="STR4NG3R/power-control"
BASE="https://github.com/$REPO/releases"

say() { printf '==> %s\n' "$*"; }
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

have() { command -v "$1" >/dev/null 2>&1; }

fetch() { # fetch URL DESTINO
	if have curl; then
		curl -fsSL --retry 3 -o "$2" "$1"
	elif have wget; then
		wget -q -O "$2" "$1"
	else
		die "se necesita curl o wget"
	fi
}

latest_version() {
	# La redireccion de /releases/latest evita la API de GitHub (y su limite de peticiones).
	if have curl; then
		url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$BASE/latest")
	else
		url=$(wget -S --spider "$BASE/latest" 2>&1 | sed -n 's/^ *[Ll]ocation: *//p' | tail -n 1 | tr -d '\r')
	fi
	v=${url##*/}
	case "$v" in
		v[0-9]*) printf '%s' "$v" ;;
		*) die "no se pudo averiguar la ultima version (¿hay algun release publicado?)" ;;
	esac
}

sha256() {
	if have sha256sum; then
		sha256sum "$1" | cut -d' ' -f1
	elif have shasum; then
		shasum -a 256 "$1" | cut -d' ' -f1
	else
		die "se necesita sha256sum o shasum para verificar la descarga"
	fi
}

case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) die "sistema no soportado: $(uname -s). En Windows usa install.ps1 (ver README)" ;;
esac
case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	armv7l | armv7*) arch=armv7 ;;
	*) die "arquitectura no soportada: $(uname -m)" ;;
esac
[ "$os" = darwin ] && [ "$arch" = armv7 ] && die "combinacion no soportada"

version=${POWER_AGENT_VERSION:-$(latest_version)}
name="power-agent_${version}_${os}_${arch}"
say "power-agent $version para $os/$arch"

tmp=$(mktemp -d 2>/dev/null || mktemp -d -t power-agent)
trap 'rm -rf "$tmp"' EXIT INT TERM

fetch "$BASE/download/$version/$name.tar.gz" "$tmp/$name.tar.gz" || die "no se pudo descargar $name.tar.gz"
fetch "$BASE/download/$version/SHA256SUMS" "$tmp/SHA256SUMS" || die "no se pudo descargar SHA256SUMS"

want=$(awk -v f="$name.tar.gz" '$2 == f { print $1 }' "$tmp/SHA256SUMS")
[ -n "$want" ] || die "$name.tar.gz no aparece en SHA256SUMS"
got=$(sha256 "$tmp/$name.tar.gz")
[ "$want" = "$got" ] || die "el SHA256 no coincide (descarga corrupta o alterada)"
say "SHA256 verificado"

tar -xzf "$tmp/$name.tar.gz" -C "$tmp"
bin="$tmp/$name/power-agent"
[ -x "$bin" ] || die "el archivo no contiene power-agent"

if [ "${POWER_AGENT_NO_INSTALL:-}" = 1 ]; then
	keep="${TMPDIR:-/tmp}/power-agent-$version"
	rm -rf "$keep" && mv "$tmp/$name" "$keep"
	say "descargado en $keep/power-agent (no se instalo)"
	exit 0
fi

# El instalador hace preguntas: que lea de la terminal aunque este script venga por una tuberia.
tty=/dev/null
if [ -r /dev/tty ] && (: </dev/tty) 2>/dev/null; then
	tty=/dev/tty
else
	say "sin terminal: no se preguntara nada (crea luego el usuario con 'sudo power-agent passwd')"
fi

if [ "$(id -u)" -eq 0 ]; then
	"$bin" install "$@" <"$tty"
elif have sudo; then
	say "se necesita administrador: sudo pedira tu contrasena"
	sudo "$bin" install "$@" <"$tty"
else
	die "ejecuta como root (no hay sudo)"
fi
