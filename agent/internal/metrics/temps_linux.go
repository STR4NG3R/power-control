package metrics

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var (
	hwmonRoot   = "/sys/class/hwmon"
	thermalRoot = "/sys/class/thermal"
	blockRoot   = "/sys/block"
)

// Grupo segun el nombre del driver hwmon (mas fiable que adivinar).
var hwmonGroup = map[string]string{
	"coretemp": GroupCPU, "k10temp": GroupCPU, "zenpower": GroupCPU, "cpu_thermal": GroupCPU,
	"x86_pkg_temp": GroupCPU, "bigcore0_thermal": GroupCPU, "bigcore1_thermal": GroupCPU,
	"littlecore_thermal": GroupCPU, "cpu0_thermal": GroupCPU, "cpu1_thermal": GroupCPU,
	"amdgpu": GroupGPU, "radeon": GroupGPU, "nouveau": GroupGPU, "xe": GroupGPU, "i915": GroupGPU,
	"gpu_thermal": GroupGPU, "panfrost": GroupGPU,
	"nvme": GroupDisk, "drivetemp": GroupDisk,
	"acpitz": GroupBoard, "soc_thermal": GroupBoard, "center_thermal": GroupBoard, "npu_thermal": GroupBoard,
	"pch_skylake": GroupBoard, "pch_cannonlake": GroupBoard, "pch_cometlake": GroupBoard, "nct6775": GroupBoard,
	"it87": GroupBoard,
}

func milli(p string) (float64, bool) {
	v, err := strconv.Atoi(readTrim(p))
	if err != nil {
		return 0, false
	}
	return float64(v) / 1000, true
}

// blockOf devuelve el disco de un hwmon de nvme/drivetemp (nvme0n1, sda...).
func blockOf(hw string) string {
	dev, err := filepath.EvalSymlinks(filepath.Join(hw, "device"))
	if err != nil {
		return ""
	}
	// drivetemp: device/block/sdX
	if ents, err := os.ReadDir(filepath.Join(dev, "block")); err == nil && len(ents) > 0 {
		return ents[0].Name()
	}
	// nvme: device = nvme0 (controlador) con hijos nvme0n1...
	if ents, err := os.ReadDir(dev); err == nil {
		base := filepath.Base(dev)
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), base+"n") {
				return e.Name()
			}
		}
	}
	return ""
}

func diskModel(block string) string {
	return readTrim(filepath.Join(blockRoot, block, "device", "model"))
}

func temps() []Temp {
	out := []Temp{}
	seenNames := map[string]bool{}
	haveDisk := map[string]bool{}
	dirs, _ := filepath.Glob(filepath.Join(hwmonRoot, "hwmon*"))
	for _, hw := range dirs {
		name := readTrim(hw + "/name")
		if name == "" {
			continue
		}
		inputs, _ := filepath.Glob(hw + "/temp*_input")
		if len(inputs) == 0 {
			continue
		}
		seenNames[name] = true
		group, ok := hwmonGroup[name]
		if !ok {
			group = classify(name)
		}
		prefix := name
		if group == GroupDisk {
			if b := blockOf(hw); b != "" {
				haveDisk[b] = true
				prefix = b
				if m := diskModel(b); m != "" {
					prefix = b + " · " + m
				}
			}
		}
		for _, in := range inputs {
			base := strings.TrimSuffix(in, "_input")
			c, ok := milli(in)
			if !ok || c <= -40 || c > 150 {
				continue
			}
			label := readTrim(base + "_label")
			t := Temp{Group: group, C: round1(c)}
			switch {
			case group == GroupCPU && label != "":
				t.Name = label // "Package id 0", "Core 3", "Tctl"
			case label != "" && len(inputs) > 1:
				t.Name = prefix + " " + label
			case len(inputs) > 1:
				t.Name = prefix + " " + strings.TrimPrefix(filepath.Base(base), "temp")
			default:
				t.Name = prefix
			}
			if v, ok := milli(base + "_max"); ok && v > c && v < 200 {
				t.High = v
			}
			if v, ok := milli(base + "_crit"); ok && v > c && v < 200 {
				t.Crit = v
			}
			out = append(out, t)
		}
	}
	// Zonas termicas sin hwmon (algunas placas ARM). Si un grupo ya tiene
	// lecturas de hwmon, la zona repetiria lo mismo (x86_pkg_temp = coretemp).
	haveGroup := map[string]bool{}
	for _, t := range out {
		haveGroup[t.Group] = true
	}
	zones, _ := filepath.Glob(filepath.Join(thermalRoot, "thermal_zone*"))
	for _, z := range zones {
		typ := readTrim(z + "/type")
		key := strings.ReplaceAll(typ, "-", "_")
		if typ == "" || seenNames[key] || seenNames[typ] {
			continue
		}
		c, ok := milli(z + "/temp")
		if !ok || c <= -40 || c > 150 {
			continue
		}
		g, ok := hwmonGroup[key]
		if !ok {
			g = classify(typ)
		}
		if haveGroup[g] && g != GroupBoard && g != GroupOther {
			continue
		}
		out = append(out, Temp{Name: strings.TrimSuffix(typ, "-thermal"), Group: g, C: round1(c)})
	}
	// Discos sin sensor en el kernel (SATA sin drivetemp, USB): smartctl, como root.
	if os.Geteuid() == 0 {
		out = append(out, smartTemps(haveDisk)...)
	}
	out = append(out, nvidiaTemps()...)
	sortTemps(out)
	return out
}
