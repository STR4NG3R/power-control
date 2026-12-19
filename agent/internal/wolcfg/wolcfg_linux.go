package wolcfg

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"

	"power-control/agent/internal/netutil"
)

// ethtool (linux/ethtool.h)
const (
	siocEthtool = 0x8946
	ethtoolGWOL = 0x5
	ethtoolSWOL = 0x6
	wakeMagic   = 1 << 5
)

type ethtoolWolinfo struct {
	Cmd       uint32
	Supported uint32
	Wolopts   uint32
	Sopass    [6]byte
}

// ifreq: nombre + union (24 bytes en 64 bits; sobra espacio en 32 bits).
type ifreq struct {
	Name [unix.IFNAMSIZ]byte
	Data uintptr
	_    [24]byte
}

var sysNet = "/sys/class/net"

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// physical devuelve las interfaces Ethernet/Wi-Fi con dispositivo real.
func physical() []Iface {
	ents, _ := os.ReadDir(sysNet)
	lanByName := map[string]bool{}
	for _, l := range netutil.LANs() {
		lanByName[l.Iface] = true
	}
	out := []Iface{}
	for _, e := range ents {
		name := e.Name()
		d := filepath.Join(sysNet, name)
		if readTrim(d+"/type") != "1" { // ARPHRD_ETHER
			continue
		}
		if _, err := os.Stat(d + "/device"); err != nil {
			continue // virtual: bridge, veth, docker, tun...
		}
		kind := "ethernet"
		if _, err := os.Stat(d + "/wireless"); err == nil {
			kind = "wifi"
		} else if _, err := os.Stat(d + "/phy80211"); err == nil {
			kind = "wifi"
		}
		out = append(out, Iface{Name: name, MAC: readTrim(d + "/address"), Kind: kind, LAN: lanByName[name],
			Wakeup: readTrim(d + "/device/power/wakeup"), Supported: "unknown"})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func ethtoolWol(name string, set *uint32) (ethtoolWolinfo, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return ethtoolWolinfo{}, err
	}
	defer unix.Close(fd)
	wol := new(ethtoolWolinfo)
	wol.Cmd = ethtoolGWOL
	if set != nil {
		wol.Cmd, wol.Wolopts = ethtoolSWOL, *set
	}
	req := new(ifreq)
	copy(req.Name[:], name)
	req.Data = uintptr(unsafe.Pointer(wol))
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), siocEthtool, uintptr(unsafe.Pointer(req)))
	runtime.KeepAlive(wol)
	if errno != 0 {
		return ethtoolWolinfo{}, errno
	}
	return *wol, nil
}

func phyName(iface string) string { return readTrim(filepath.Join(sysNet, iface, "phy80211", "name")) }

// iwWowlan lee soporte y estado de WoWLAN con "iw" (nl80211).
func iwWowlan(phy string) (supported, enabled bool, err error) {
	info, err := exec.Command("iw", "phy", phy, "info").Output()
	if err != nil {
		return false, false, err
	}
	supported = parseIwSupport(string(info))
	show, err := exec.Command("iw", "phy", phy, "wowlan", "show").Output()
	if err != nil {
		return supported, false, err
	}
	return supported, parseIwEnabled(string(show)), nil
}

// parseIwSupport busca "wake up on magic packet" dentro de "WoWLAN support:".
func parseIwSupport(info string) bool {
	in := false
	for _, l := range strings.Split(info, "\n") {
		t := strings.TrimSpace(l)
		if t == "WoWLAN support:" {
			in = true
			continue
		}
		if in && !strings.HasPrefix(t, "*") && !strings.HasPrefix(l, "\t\t") {
			in = false
		}
		if in && strings.Contains(t, "magic packet") {
			return true
		}
	}
	return false
}

func parseIwEnabled(show string) bool {
	return !strings.Contains(show, "WoWLAN is disabled") && strings.Contains(show, "magic packet")
}

var check = func() Status {
	st := Status{}
	for _, i := range physical() {
		switch i.Kind {
		case "ethernet":
			w, err := ethtoolWol(i.Name, nil)
			switch {
			case errors.Is(err, unix.EPERM):
				i.Note = "sin permisos para leerlo: ejecuta como root"
			case errors.Is(err, unix.EOPNOTSUPP):
				i.Supported, i.Note = "no", "el driver no soporta Wake-on-LAN"
			case err != nil:
				i.Note = err.Error()
			default:
				i.Supported = map[bool]string{true: "yes", false: "no"}[w.Supported&wakeMagic != 0]
				i.Enabled = w.Wolopts&wakeMagic != 0
				if i.Supported == "no" {
					i.Note = "la tarjeta no admite paquete magico"
				}
			}
		case "wifi":
			phy := phyName(i.Name)
			if phy == "" {
				i.Note = "no se encontro el dispositivo nl80211"
				break
			}
			if _, err := exec.LookPath("iw"); err != nil {
				i.Note = "instala 'iw' para comprobar Wake-on-WLAN"
				break
			}
			sup, en, err := iwWowlan(phy)
			if err != nil && !sup {
				i.Note = "no se pudo consultar con iw: " + err.Error()
				break
			}
			i.Supported, i.Enabled = map[bool]string{true: "yes", false: "no"}[sup], en
			if sup {
				i.Note = "Wi-Fi: solo despierta desde suspension"
			} else {
				i.Note = "la tarjeta Wi-Fi no admite Wake-on-WLAN por paquete magico"
			}
		}
		// Desde suspension, el dispositivo PCI/USB tambien debe poder despertar al sistema.
		if i.Supported == "yes" && i.Enabled && i.Wakeup == "disabled" {
			i.Enabled = false
			i.Note = strings.TrimSpace(i.Note + "; el dispositivo no tiene permitido despertar al sistema (power/wakeup)")
		}
		st.Ifaces = append(st.Ifaces, i)
	}
	st.Notes = append(st.Notes,
		"Para despertar desde apagado (no solo suspension) activa Wake-on-LAN / 'Power on by PCI-E' en la BIOS/UEFI; eso no se puede comprobar desde el sistema.")
	return st
}

func enable() ([]string, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("activar Wake-on-LAN requiere root (sudo)")
	}
	var done []string
	var errs []string
	nm := nmRunning()
	for _, i := range physical() {
		changed := false
		switch i.Kind {
		case "ethernet":
			w, err := ethtoolWol(i.Name, nil)
			if err != nil || w.Supported&wakeMagic == 0 {
				continue
			}
			if w.Wolopts&wakeMagic == 0 {
				// Solo magic: otras opciones (p. ej. despertar con cualquier trafico) causan arranques fantasma.
				opts := uint32(wakeMagic)
				if _, err := ethtoolWol(i.Name, &opts); err != nil {
					errs = append(errs, i.Name+": "+err.Error())
					continue
				}
				changed = true
			}
			if nm {
				done = append(done, nmPersist(i, "802-3-ethernet.wake-on-lan")...)
			}
		case "wifi":
			phy := phyName(i.Name)
			sup, en, _ := iwWowlan(phy)
			if !sup {
				continue
			}
			if !en {
				if out, err := exec.Command("iw", "phy", phy, "wowlan", "enable", "magic-packet").CombinedOutput(); err != nil {
					errs = append(errs, i.Name+": iw: "+strings.TrimSpace(string(out)))
					continue
				}
				changed = true
			}
			if nm {
				done = append(done, nmPersist(i, "802-11-wireless.wake-on-wlan")...)
			}
		default:
			continue
		}
		if p := filepath.Join(sysNet, i.Name, "device", "power", "wakeup"); i.Wakeup == "disabled" {
			if err := os.WriteFile(p, []byte("enabled"), 0o644); err != nil {
				errs = append(errs, i.Name+": power/wakeup: "+err.Error())
			} else {
				done = append(done, i.Name+": permitido despertar al sistema (power/wakeup)")
			}
		}
		if changed {
			done = append(done, i.Name+": paquete magico activado")
		}
	}
	if len(errs) > 0 {
		return done, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return done, nil
}

func nmRunning() bool {
	out, err := exec.Command("nmcli", "-t", "-f", "RUNNING", "general").Output()
	return err == nil && strings.TrimSpace(string(out)) == "running"
}

// nmPersist guarda la opcion en los perfiles de NetworkManager de la interfaz,
// porque al reactivar la conexion NM reaplica su configuracion.
//   - Ethernet: perfiles atados a la interfaz o a su MAC, o sin atar.
//   - Wi-Fi: solo el perfil activo (las demas redes guardadas no se tocan).
func nmPersist(i Iface, key string) []string {
	var uuids []string
	if i.Kind == "wifi" {
		out, err := exec.Command("nmcli", "-g", "GENERAL.CON-UUID", "device", "show", i.Name).Output()
		if u := strings.TrimSpace(string(out)); err == nil && u != "" {
			uuids = append(uuids, u)
		}
	} else {
		out, err := exec.Command("nmcli", "-t", "-f", "UUID,TYPE", "connection", "show").Output()
		if err != nil {
			return nil
		}
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			uuid, typ, ok := strings.Cut(l, ":")
			if !ok || typ != "802-3-ethernet" {
				continue
			}
			b, err := exec.Command("nmcli", "-g", "connection.interface-name,802-3-ethernet.mac-address",
				"connection", "show", uuid).Output()
			if err != nil {
				continue
			}
			f := strings.SplitN(strings.TrimSpace(string(b)), "\n", 2)
			ifn, mac := strings.TrimSpace(f[0]), ""
			if len(f) > 1 {
				mac = strings.ReplaceAll(strings.TrimSpace(f[1]), `\:`, ":")
			}
			if (ifn == "" || ifn == i.Name) && (mac == "" || strings.EqualFold(mac, i.MAC)) {
				uuids = append(uuids, uuid)
			}
		}
	}
	var done []string
	for _, u := range uuids {
		cur, _ := exec.Command("nmcli", "-g", key, "connection", "show", u).Output()
		if strings.Contains(string(cur), "magic") {
			continue
		}
		if err := exec.Command("nmcli", "connection", "modify", u, key, "magic").Run(); err == nil {
			name, _ := exec.Command("nmcli", "-g", "connection.id", "connection", "show", u).Output()
			done = append(done, fmt.Sprintf("%s: NetworkManager %q guardado con %s=magic", i.Name,
				strings.TrimSpace(string(name)), key))
		}
	}
	return done
}
