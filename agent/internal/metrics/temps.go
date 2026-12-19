package metrics

import (
	"context"
	"encoding/json"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Grupos de temperatura que muestra el dashboard, en este orden.
const (
	GroupCPU     = "cpu"
	GroupGPU     = "gpu"
	GroupDisk    = "disk"
	GroupBoard   = "board"   // placa, chipset, ACPI, SoC
	GroupNet     = "net"     // Wi-Fi, NIC
	GroupBattery = "battery" //
	GroupOther   = "other"
)

var groupOrder = map[string]int{GroupCPU: 0, GroupGPU: 1, GroupDisk: 2, GroupBoard: 3, GroupNet: 4, GroupBattery: 5, GroupOther: 6}

// Temp es una lectura de temperatura. High/Crit vienen del sensor si los da.
type Temp struct {
	Name  string  `json:"name"`
	Group string  `json:"group"`
	C     float64 `json:"c"`
	High  float64 `json:"high,omitempty"`
	Crit  float64 `json:"crit,omitempty"`
	State string  `json:"state,omitempty"` // "standby": disco en reposo (no se despierta para leerlo)
}

// summary dice si el sensor resume todo el chip ("Package id 0", "Tctl"): va primero.
func summary(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(n, "package") || n == "tctl" || n == "tdie" || strings.HasPrefix(n, "composite")
}

func sortTemps(t []Temp) {
	sort.SliceStable(t, func(i, j int) bool {
		if groupOrder[t[i].Group] != groupOrder[t[j].Group] {
			return groupOrder[t[i].Group] < groupOrder[t[j].Group]
		}
		if summary(t[i].Name) != summary(t[j].Name) {
			return summary(t[i].Name)
		}
		return natLess(t[i].Name, t[j].Name)
	})
}

var digits = regexp.MustCompile(`\d+|\D+`)

// natLess ordena "Core 2" antes que "Core 10".
func natLess(a, b string) bool {
	pa, pb := digits.FindAllString(a, -1), digits.FindAllString(b, -1)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea == nil && eb == nil {
			return na < nb
		}
		return pa[i] < pb[i]
	}
	return len(pa) < len(pb)
}

// classify adivina el grupo por el nombre del sensor (macOS, Windows y sensores
// de Linux sin driver conocido).
func classify(name string) string {
	n := strings.ToLower(name)
	switch {
	case strings.Contains(n, "gpu") || strings.Contains(n, "amdgpu") || strings.Contains(n, "nouveau") ||
		strings.Contains(n, "radeon") || strings.Contains(n, "mali") || strings.Contains(n, "panthor"):
		return GroupGPU
	case strings.Contains(n, "nvme") || strings.Contains(n, "nand") || strings.Contains(n, "ssd") ||
		strings.Contains(n, "disk") || strings.Contains(n, "drivetemp") || strings.Contains(n, "hdd"):
		return GroupDisk
	case strings.Contains(n, "batt") || strings.Contains(n, "gas gauge"):
		return GroupBattery
	case strings.Contains(n, "wifi") || strings.Contains(n, "iwl") || strings.Contains(n, "ath") ||
		strings.Contains(n, "mt7") || strings.Contains(n, "r8169") || strings.Contains(n, "phy"):
		return GroupNet
	case strings.Contains(n, "cpu") || strings.Contains(n, "core") || strings.Contains(n, "package") ||
		strings.Contains(n, "k10temp") || strings.Contains(n, "zenpower") || strings.Contains(n, "tdie") ||
		strings.Contains(n, "tctl") || strings.Contains(n, "pmu") || strings.Contains(n, "x86_pkg") ||
		strings.Contains(n, "bigcore") || strings.Contains(n, "littlecore"):
		return GroupCPU
	case strings.Contains(n, "acpi") || strings.Contains(n, "pch") || strings.Contains(n, "soc") ||
		strings.Contains(n, "thermalzone") || strings.Contains(n, "board") || strings.Contains(n, "center") ||
		strings.Contains(n, "npu") || strings.Contains(n, "chipset"):
		return GroupBoard
	}
	return GroupOther
}

// ------------------------------------------------------------------ cache de comandos lentos

// cached guarda el resultado de un comando lento (smartctl, PowerShell,
// nvidia-smi). get nunca bloquea el muestreo: devuelve el ultimo valor y, si
// caduco, lo actualiza en segundo plano.
type cached struct {
	mu      sync.Mutex
	ttl     time.Duration
	at      time.Time
	val     []Temp
	running bool
}

func (c *cached) get(f func() []Temp) []Temp {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.running && (c.at.IsZero() || time.Since(c.at) >= c.ttl) {
		c.running = true
		go func() {
			v := f()
			c.mu.Lock()
			c.val, c.at, c.running = v, time.Now(), false
			c.mu.Unlock()
		}()
	}
	return c.val
}

func runJSON(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

// ------------------------------------------------------------------ NVIDIA (todas las plataformas)

var nvidiaCache = cached{ttl: 10 * time.Second}

func nvidiaTemps() []Temp {
	return nvidiaCache.get(func() []Temp {
		if _, err := exec.LookPath("nvidia-smi"); err != nil {
			return nil
		}
		out, err := runJSON(5*time.Second, "nvidia-smi", "--query-gpu=index,name,temperature.gpu",
			"--format=csv,noheader,nounits")
		if err != nil {
			return nil
		}
		return parseNvidiaSMI(string(out))
	})
}

func parseNvidiaSMI(out string) []Temp {
	var t []Temp
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(l, ",")
		if len(f) != 3 {
			continue
		}
		c, err := strconv.ParseFloat(strings.TrimSpace(f[2]), 64)
		if err != nil {
			continue
		}
		t = append(t, Temp{Name: strings.TrimSpace(f[1]), Group: GroupGPU, C: c})
	}
	return t
}

// ------------------------------------------------------------------ smartctl (discos SATA/USB, macOS)

var smartCache = cached{ttl: 5 * time.Minute}

type smartOut struct {
	Device struct {
		Name string `json:"name"`
	} `json:"device"`
	ModelName   string `json:"model_name"`
	Temperature struct {
		Current *float64 `json:"current"`
	} `json:"temperature"`
	Smartctl struct {
		Messages []struct {
			String string `json:"string"`
		} `json:"messages"`
	} `json:"smartctl"`
}

// smartTemps lee la temperatura de los discos con smartctl. "-n standby" evita
// despertar discos dormidos (importante en un NAS). skip lista dispositivos que
// ya tienen sensor propio (p. ej. NVMe por hwmon).
func smartTemps(skip map[string]bool) []Temp {
	return smartCache.get(func() []Temp {
		if _, err := exec.LookPath("smartctl"); err != nil {
			return nil
		}
		scan, err := runJSON(10*time.Second, "smartctl", "--scan", "-j")
		if err != nil {
			return nil
		}
		var s struct {
			Devices []struct {
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"devices"`
		}
		if json.Unmarshal(scan, &s) != nil {
			return nil
		}
		var out []Temp
		for _, d := range s.Devices {
			base := d.Name[strings.LastIndex(d.Name, "/")+1:]
			if skip[base] {
				continue
			}
			args := []string{"-n", "standby", "-A", "-i", "-j", d.Name}
			if d.Type != "" {
				args = append([]string{"-d", d.Type}, args...)
			}
			b, _ := runJSON(15*time.Second, "smartctl", args...) // exit != 0 tambien trae JSON
			if t, ok := parseSmart(b, base); ok {
				out = append(out, t)
			}
		}
		return out
	})
}

func parseSmart(b []byte, base string) (Temp, bool) {
	var o smartOut
	if len(b) == 0 || json.Unmarshal(b, &o) != nil {
		return Temp{}, false
	}
	name := base
	if o.ModelName != "" {
		name = base + " · " + o.ModelName
	}
	if o.Temperature.Current != nil {
		return Temp{Name: name, Group: GroupDisk, C: *o.Temperature.Current}, true
	}
	// Con -n standby, un disco dormido no se lee (y no se despierta).
	for _, m := range o.Smartctl.Messages {
		if strings.Contains(strings.ToUpper(m.String), "STANDBY") || strings.Contains(strings.ToUpper(m.String), "SLEEP") {
			return Temp{Name: base, Group: GroupDisk, State: "standby"}, true
		}
	}
	return Temp{}, false
}
