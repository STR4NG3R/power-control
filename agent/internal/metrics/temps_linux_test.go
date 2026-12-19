package metrics

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, p, v string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(v+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Arbol /sys falso: CPU AMD, GPU amdgpu, NVMe, zona termica duplicada y otra de placa ARM.
func TestHwmonFake(t *testing.T) {
	root := t.TempDir()
	oldH, oldT, oldB := hwmonRoot, thermalRoot, blockRoot
	hwmonRoot, thermalRoot, blockRoot = filepath.Join(root, "hwmon"), filepath.Join(root, "thermal"), filepath.Join(root, "block")
	defer func() { hwmonRoot, thermalRoot, blockRoot = oldH, oldT, oldB }()
	write(t, blockRoot+"/nvme0n1/device/model", "Samsung SSD 980")

	h := hwmonRoot
	write(t, h+"/hwmon0/name", "k10temp")
	write(t, h+"/hwmon0/temp1_input", "61250")
	write(t, h+"/hwmon0/temp1_label", "Tctl")
	write(t, h+"/hwmon0/temp3_input", "55000")
	write(t, h+"/hwmon0/temp3_label", "Tccd1")
	write(t, h+"/hwmon1/name", "amdgpu")
	write(t, h+"/hwmon1/temp1_input", "48000")
	write(t, h+"/hwmon1/temp1_label", "edge")
	write(t, h+"/hwmon1/temp1_crit", "100000")
	// nvme: device -> nvme0 con hijo nvme0n1
	dev := filepath.Join(root, "devices", "nvme0")
	os.MkdirAll(filepath.Join(dev, "nvme0n1"), 0o755)
	write(t, h+"/hwmon2/name", "nvme")
	write(t, h+"/hwmon2/temp1_input", "38850")
	write(t, h+"/hwmon2/temp1_label", "Composite")
	os.Symlink(dev, h+"/hwmon2/device")
	write(t, h+"/hwmon3/name", "ACAD") // sin sensores de temperatura
	write(t, h+"/hwmon4/name", "foo")
	write(t, h+"/hwmon4/temp1_input", "-273000") // lectura absurda: se ignora
	write(t, thermalRoot+"/thermal_zone0/type", "x86_pkg_temp")
	write(t, thermalRoot+"/thermal_zone0/temp", "61000")
	write(t, thermalRoot+"/thermal_zone1/type", "center-thermal")
	write(t, thermalRoot+"/thermal_zone1/temp", "44000")

	got := map[string]Temp{}
	var order []string
	for _, x := range temps() {
		got[x.Name] = x
		order = append(order, x.Group+":"+x.Name)
	}
	if x := got["Tctl"]; x.Group != GroupCPU || x.C != 61.3 && x.C != 61.2 {
		t.Errorf("Tctl: %+v", x)
	}
	if x := got["amdgpu"]; x.Group != GroupGPU || x.Crit != 100 {
		t.Errorf("amdgpu: %+v", x)
	}
	if x, ok := got["nvme0n1 · Samsung SSD 980"]; !ok || x.Group != GroupDisk {
		t.Errorf("nvme: %v", order)
	}
	if _, dup := got["x86_pkg_temp"]; dup {
		t.Error("zona termica de CPU duplicada")
	}
	if x := got["center"]; x.Group != GroupBoard {
		t.Errorf("zona de placa: %+v (%v)", x, order)
	}
	if _, bad := got["foo"]; bad {
		t.Error("lectura absurda incluida")
	}
	if order[0] != "cpu:Tctl" {
		t.Errorf("orden: %v", order)
	}
}
