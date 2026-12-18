package netutil

import (
	"net"
	"testing"
)

func TestSkipIface(t *testing.T) {
	for _, n := range []string{"docker0", "br-1a2b", "veth12", "tailscale0", "utun3", "wg0", "vEthernet (WSL)", "awdl0"} {
		if !skipIface(n) {
			t.Errorf("%s deberia ignorarse", n)
		}
	}
	for _, n := range []string{"eth0", "enp1s0f1", "wlp2s0", "en0", "Wi-Fi", "Ethernet"} {
		if skipIface(n) {
			t.Errorf("%s no deberia ignorarse", n)
		}
	}
}

func TestPrivate(t *testing.T) {
	for ip, want := range map[string]bool{"192.168.100.57": true, "10.1.2.3": true, "172.20.0.1": true,
		"100.74.121.67": false, "8.8.8.8": false, "169.254.1.1": false} {
		if isPrivate(net.ParseIP(ip).To4()) != want {
			t.Errorf("%s: esperado %v", ip, want)
		}
	}
}

func TestLANDetection(t *testing.T) {
	old := Interfaces
	defer func() { Interfaces = old; Invalidate() }()
	Interfaces = net.Interfaces
	Invalidate()
	for _, l := range LANs() {
		if l.Net == nil || !l.Net.Contains(l.IP) || l.Broadcast == nil || !isPrivate(l.IP) {
			t.Errorf("LAN incoherente: %+v", l)
		}
		if !InLAN(l.IP) {
			t.Errorf("InLAN(%s) = false", l.IP)
		}
	}
	if InLAN(net.ParseIP("8.8.8.8")) || InLAN(net.ParseIP("::1")) {
		t.Error("IP publica / IPv6 considerada LAN")
	}
}
