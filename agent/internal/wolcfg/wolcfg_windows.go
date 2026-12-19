package wolcfg

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"power-control/agent/internal/netutil"
)

type winAdapter struct {
	Name  string `json:"Name"`
	Desc  string `json:"Desc"`
	MAC   string `json:"Mac"`
	Media string `json:"Media"`
	Magic string `json:"Magic"` // Enabled | Disabled | Unsupported | ""
}

const psList = `[Console]::OutputEncoding=[Text.Encoding]::UTF8
@(Get-NetAdapter -Physical | ForEach-Object {
  $pm = Get-NetAdapterPowerManagement -Name $_.Name -ErrorAction SilentlyContinue
  [pscustomobject]@{Name=$_.Name; Desc=$_.InterfaceDescription; Mac=$_.MacAddress;
    Media=[string]$_.PhysicalMediaType; Magic=[string]$pm.WakeOnMagicPacket}
}) | ConvertTo-Json -Compress`

func powershell(script string) ([]byte, error) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	return cmd.Output()
}

func parseAdapters(b []byte) ([]winAdapter, error) {
	s := strings.TrimSpace(string(b))
	if s == "" {
		return nil, nil
	}
	if strings.HasPrefix(s, "{") { // un solo adaptador: ConvertTo-Json no devuelve lista
		s = "[" + s + "]"
	}
	var out []winAdapter
	err := json.Unmarshal([]byte(s), &out)
	return out, err
}

// wakeArmed devuelve los dispositivos con permiso para despertar al equipo.
func wakeArmed() map[string]bool {
	out, err := exec.Command("powercfg", "/devicequery", "wake_armed").Output()
	m := map[string]bool{}
	if err != nil {
		return m
	}
	for _, l := range strings.Split(string(out), "\n") {
		if t := strings.TrimSpace(l); t != "" {
			m[strings.ToLower(t)] = true
		}
	}
	return m
}

func normMAC(m string) string { return strings.ToLower(strings.ReplaceAll(m, "-", ":")) }

func fastStartup() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Power`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("HiberbootEnabled")
	return err == nil && v == 1
}

var check = func() Status {
	st := Status{}
	out, err := powershell(psList)
	ads, perr := parseAdapters(out)
	if err != nil || perr != nil {
		st.Notes = append(st.Notes, "no se pudo consultar los adaptadores con PowerShell")
		return st
	}
	lanMACs := map[string]bool{}
	for _, l := range netutil.LANs() {
		lanMACs[l.MAC.String()] = true
	}
	armed := wakeArmed()
	for _, a := range ads {
		i := Iface{Name: a.Name, MAC: normMAC(a.MAC), Kind: "ethernet", LAN: lanMACs[normMAC(a.MAC)]}
		if strings.Contains(a.Media, "802.11") || strings.Contains(strings.ToLower(a.Media), "wireless") {
			i.Kind = "wifi"
		}
		switch a.Magic {
		case "Enabled":
			i.Supported, i.Enabled = "yes", true
		case "Disabled":
			i.Supported = "yes"
		case "Unsupported":
			i.Supported, i.Note = "no", "el adaptador no soporta paquete magico"
		default:
			i.Supported, i.Note = "unknown", "el driver no informa de Wake-on-LAN"
		}
		if i.Enabled && !armed[strings.ToLower(a.Desc)] {
			i.Enabled = false
			i.Wakeup = "disabled"
			i.Note = "no tiene permitido activar el equipo (Administrador de dispositivos → Administración de energía)"
		}
		if i.Kind == "wifi" && i.Supported == "yes" {
			i.Note = strings.TrimSpace(i.Note + " Wi-Fi: solo despierta desde suspension")
		}
		st.Ifaces = append(st.Ifaces, i)
	}
	if fastStartup() {
		st.Notes = append(st.Notes, "El Inicio rapido esta activado: desactivalo (Opciones de energia) para despertar desde apagado.")
	}
	st.Notes = append(st.Notes, "Para despertar desde apagado activa tambien Wake-on-LAN en la BIOS/UEFI.")
	return st
}

func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func enable() ([]string, error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, errors.New("activar Wake-on-LAN requiere una consola de administrador")
	}
	out, err := powershell(psList)
	if err != nil {
		return nil, err
	}
	ads, err := parseAdapters(out)
	if err != nil {
		return nil, err
	}
	armed := wakeArmed()
	var done, errs []string
	for _, a := range ads {
		if a.Magic != "Enabled" && a.Magic != "Disabled" {
			continue // sin soporte
		}
		if a.Magic == "Disabled" {
			if _, err := powershell("Set-NetAdapterPowerManagement -Name " + psQuote(a.Name) +
				" -WakeOnMagicPacket Enabled -NoRestart -ErrorAction Stop"); err != nil {
				errs = append(errs, a.Name+": "+err.Error())
				continue
			}
			done = append(done, a.Name+": Wake on Magic Packet activado")
		}
		if !armed[strings.ToLower(a.Desc)] {
			if o, err := exec.Command("powercfg", "/deviceenablewake", a.Desc).CombinedOutput(); err != nil {
				errs = append(errs, fmt.Sprintf("%s: powercfg: %s", a.Name, strings.TrimSpace(string(o))))
				continue
			}
			done = append(done, a.Name+": permitido activar el equipo (powercfg /deviceenablewake)")
		}
	}
	if len(errs) > 0 {
		return done, errors.New(strings.Join(errs, "; "))
	}
	return done, nil
}
