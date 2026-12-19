package wolcfg

import (
	"errors"
	"os"
	"os/exec"
	"strings"

	"power-control/agent/internal/netutil"
)

// parsePmsetCap dice si "pmset -g cap" lista la capacidad womp.
func parsePmsetCap(out string) bool {
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == "womp" {
			return true
		}
	}
	return false
}

// parsePmsetWomp lee "womp  1" de "pmset -g".
func parsePmsetWomp(out string) bool {
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && f[0] == "womp" {
			return f[1] == "1"
		}
	}
	return false
}

// hardwarePorts mapea dispositivo -> tipo ("Wi-Fi", "Ethernet"...) desde networksetup.
func hardwarePorts() map[string]string {
	out, err := exec.Command("networksetup", "-listallhardwareports").Output()
	if err != nil {
		return map[string]string{}
	}
	return parseHardwarePorts(string(out))
}

func parseHardwarePorts(out string) map[string]string {
	m := map[string]string{}
	port := ""
	for _, l := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(l, "Hardware Port: "); ok {
			port = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(l, "Device: "); ok && port != "" {
			m[strings.TrimSpace(v)] = port
		}
	}
	return m
}

var check = func() Status {
	st := Status{}
	capOut, err := exec.Command("pmset", "-g", "cap").Output()
	supported := "unknown"
	if err == nil {
		supported = map[bool]string{true: "yes", false: "no"}[parsePmsetCap(string(capOut))]
	}
	cur, _ := exec.Command("pmset", "-g").Output()
	enabled := parsePmsetWomp(string(cur))
	ports := hardwarePorts()
	for _, l := range netutil.LANs() {
		i := Iface{Name: l.Iface, MAC: l.MAC.String(), Kind: "ethernet", LAN: true, Supported: supported, Enabled: enabled}
		if p := ports[l.Iface]; strings.Contains(p, "Wi-Fi") {
			i.Kind = "wifi"
			i.Note = "Wi-Fi: macOS solo despierta desde reposo y no siempre por paquete magico; usa Ethernet si puedes"
		}
		st.Ifaces = append(st.Ifaces, i)
	}
	if supported == "no" {
		st.Notes = append(st.Notes, "Este Mac no ofrece 'Despertar para acceso a la red' (pmset no lista womp).")
	}
	st.Notes = append(st.Notes, "Un Mac despierta por red solo desde reposo, no desde apagado.")
	return st
}

func enable() ([]string, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("activar Wake-on-LAN requiere root (sudo)")
	}
	capOut, err := exec.Command("pmset", "-g", "cap").Output()
	if err != nil || !parsePmsetCap(string(capOut)) {
		return nil, errors.New("este Mac no soporta 'Despertar para acceso a la red'")
	}
	cur, _ := exec.Command("pmset", "-g").Output()
	if parsePmsetWomp(string(cur)) {
		return nil, nil
	}
	if out, err := exec.Command("pmset", "-a", "womp", "1").CombinedOutput(); err != nil {
		return nil, errors.New("pmset: " + strings.TrimSpace(string(out)))
	}
	return []string{"pmset -a womp 1 (Despertar para acceso a la red)"}, nil
}
