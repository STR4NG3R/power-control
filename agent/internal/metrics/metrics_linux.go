package metrics

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", ""))
}

func model() string {
	if m := readTrim("/proc/device-tree/model"); m != "" {
		return m // placas ARM (RK3588, Raspberry Pi...)
	}
	vendor, product := readTrim("/sys/class/dmi/id/sys_vendor"), readTrim("/sys/class/dmi/id/product_name")
	return strings.TrimSpace(vendor + " " + product)
}

// cpuFreq devuelve una entrada por politica de cpufreq (p. ej. A55/A76 en RK3588).
func cpuFreq() []CPUFreq {
	out := []CPUFreq{}
	pols, _ := filepath.Glob("/sys/devices/system/cpu/cpufreq/policy*")
	sort.Strings(pols)
	for _, p := range pols {
		f := CPUFreq{CPUs: readTrim(p + "/related_cpus"), Gov: readTrim(p + "/scaling_governor")}
		if v, err := strconv.Atoi(readTrim(p + "/scaling_cur_freq")); err == nil {
			mhz := v / 1000
			f.CurMHz = &mhz
		}
		if v, err := strconv.Atoi(readTrim(p + "/cpuinfo_max_freq")); err == nil {
			mhz := v / 1000
			f.MaxMHz = &mhz
		}
		out = append(out, f)
	}
	return out
}

func ifaceStates() map[string]string {
	out := map[string]string{}
	dirs, _ := filepath.Glob("/sys/class/net/*")
	for _, d := range dirs {
		out[filepath.Base(d)] = readTrim(d + "/operstate")
	}
	return out
}
