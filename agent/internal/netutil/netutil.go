// Package netutil identifica las redes LAN locales (IPv4 privadas, sin VPN ni
// bridges de contenedores) y responde si una IP pertenece a ellas.
package netutil

import (
	"net"
	"strings"
	"sync"
	"time"
)

// Prefijos de interfaces que nunca son "la LAN": contenedores, VMs y VPNs.
var skipPrefixes = []string{
	"docker", "br-", "veth", "virbr", "vmnet", "vboxnet", "vethernet", "tailscale", "utun",
	"tun", "tap", "wg", "zt", "awdl", "llw", "anpi", "ham", "podman", "cni", "flannel", "lxc", "lxd",
}

// LAN es una red local directamente conectada.
type LAN struct {
	Iface     string
	IP        net.IP
	Net       *net.IPNet
	Broadcast net.IP
	MAC       net.HardwareAddr
}

var (
	privateNets = mustNets("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")
	cacheMu     sync.Mutex
	cacheAt     time.Time
	cacheLANs   []LAN
	// Interfaces permite sustituir net.Interfaces en pruebas.
	Interfaces = net.Interfaces
	// ExtraLANs se anade a las redes detectadas (pruebas sobre loopback).
	ExtraLANs []LAN
)

func mustNets(cidrs ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		out = append(out, n)
	}
	return out
}

func skipIface(name string) bool {
	n := strings.ToLower(name)
	for _, p := range skipPrefixes {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func isPrivate(ip net.IP) bool {
	for _, n := range privateNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// LANs devuelve las redes locales (cache de 10 s; las interfaces cambian poco).
func LANs() []LAN {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if time.Since(cacheAt) < 10*time.Second && cacheLANs != nil {
		return cacheLANs
	}
	cacheLANs = append(detect(), ExtraLANs...)
	cacheAt = time.Now()
	return cacheLANs
}

// Invalidate fuerza a releer las interfaces en la siguiente llamada.
func Invalidate() {
	cacheMu.Lock()
	cacheAt = time.Time{}
	cacheMu.Unlock()
}

func detect() []LAN {
	ifaces, err := Interfaces()
	if err != nil {
		return []LAN{}
	}
	out := []LAN{}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 ||
			ifc.Flags&net.FlagPointToPoint != 0 || ifc.Flags&net.FlagBroadcast == 0 || skipIface(ifc.Name) {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil || !isPrivate(ip4) {
				continue
			}
			mask := net.IP(ipn.Mask).To4()
			if mask == nil {
				mask = net.IP(ipn.Mask[len(ipn.Mask)-4:])
			}
			bc := make(net.IP, 4)
			for i := range bc {
				bc[i] = ip4[i] | ^mask[i]
			}
			out = append(out, LAN{Iface: ifc.Name, IP: ip4, Net: &net.IPNet{IP: ip4.Mask(net.IPMask(mask)),
				Mask: net.IPMask(mask)}, Broadcast: bc, MAC: ifc.HardwareAddr})
		}
	}
	return out
}

// InLAN dice si ip pertenece a alguna red local.
func InLAN(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	for _, l := range LANs() {
		if l.Net.Contains(ip4) {
			return true
		}
	}
	return false
}

// LANFor devuelve la red local que contiene ip.
func LANFor(ip net.IP) (LAN, bool) {
	ip4 := ip.To4()
	for _, l := range LANs() {
		if ip4 != nil && l.Net.Contains(ip4) {
			return l, true
		}
	}
	return LAN{}, false
}

// Broadcasts devuelve el broadcast dirigido de cada LAN (sin repetir).
func Broadcasts() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, l := range LANs() {
		s := l.Broadcast.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// LocalIPFor devuelve la IP local con la que el sistema llegaria a dst (sin enviar nada).
func LocalIPFor(dst net.IP) net.IP {
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: dst, Port: 9})
	if err != nil {
		return nil
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.To4()
}

// MACFor devuelve la MAC de la interfaz que tiene la IP local ip.
func MACFor(ip net.IP) net.HardwareAddr {
	for _, l := range LANs() {
		if l.IP.Equal(ip) {
			return l.MAC
		}
	}
	return nil
}
