package metrics

import (
	"strings"
	"testing"
	"time"
)

func TestClassify(t *testing.T) {
	for name, want := range map[string]string{
		"coretemp_core_0": GroupCPU, "PMU tdie1": GroupCPU, "Tctl": GroupCPU, "bigcore0-thermal": GroupCPU,
		"amdgpu": GroupGPU, "gpu-thermal": GroupGPU, "GPU MTR Temp Sensor1": GroupGPU,
		"nvme_composite": GroupDisk, "NAND CH0 temp": GroupDisk,
		"acpitz": GroupBoard, "soc-thermal": GroupBoard, "ThermalZone \\_TZ.TZ00": GroupBoard,
		"iwlwifi_1": GroupNet, "gas gauge battery": GroupBattery, "foo": GroupOther,
	} {
		if got := classify(name); got != want {
			t.Errorf("%q: %s, esperado %s", name, got, want)
		}
	}
}

func TestSortTemps(t *testing.T) {
	ts := []Temp{{Name: "nvme0n1", Group: GroupDisk}, {Name: "Core 10", Group: GroupCPU}, {Name: "Core 2", Group: GroupCPU},
		{Name: "Package id 0", Group: GroupCPU}, {Name: "amdgpu", Group: GroupGPU}, {Name: "acpitz", Group: GroupBoard}}
	sortTemps(ts)
	var got []string
	for _, x := range ts {
		got = append(got, x.Name)
	}
	if strings.Join(got, ",") != "Package id 0,Core 2,Core 10,amdgpu,nvme0n1,acpitz" {
		t.Fatalf("orden: %v", got)
	}
}

func TestParseNvidiaSMI(t *testing.T) {
	ts := parseNvidiaSMI("0, NVIDIA GeForce RTX 3060, 47\n1, NVIDIA RTX A2000, 39\nbasura\n")
	if len(ts) != 2 || ts[0].Name != "NVIDIA GeForce RTX 3060" || ts[0].C != 47 || ts[0].Group != GroupGPU {
		t.Fatalf("%+v", ts)
	}
}

func TestParseSmart(t *testing.T) {
	ok := `{"device":{"name":"/dev/sda"},"model_name":"WDC WD40EFRX","temperature":{"current":36}}`
	if x, found := parseSmart([]byte(ok), "sda"); !found || x.C != 36 || x.Name != "sda · WDC WD40EFRX" {
		t.Fatalf("%+v", x)
	}
	standby := `{"smartctl":{"messages":[{"string":"Device is in STANDBY mode, exit(2)","severity":"information"}],"exit_status":2}}`
	if x, found := parseSmart([]byte(standby), "sdb"); !found || x.State != "standby" {
		t.Fatalf("standby: %+v", x)
	}
	denied := `{"smartctl":{"messages":[{"string":"Smartctl open device: /dev/sda failed: Permission denied"}],"exit_status":2}}`
	if _, found := parseSmart([]byte(denied), "sda"); found {
		t.Fatal("permiso denegado leido como dato")
	}
	if _, found := parseSmart(nil, "sda"); found {
		t.Fatal("vacio")
	}
}

func TestCachedNeverBlocks(t *testing.T) {
	c := cached{ttl: time.Hour}
	release := make(chan struct{})
	calls := 0
	slow := func() []Temp { calls++; <-release; return []Temp{{Name: "sda", C: 30}} }
	start := time.Now()
	if v := c.get(slow); v != nil {
		t.Fatal("primer valor deberia estar vacio")
	}
	c.get(slow) // en curso: no lanza otra
	if time.Since(start) > 100*time.Millisecond {
		t.Fatal("get bloqueo")
	}
	close(release)
	deadline := time.Now().Add(time.Second)
	for {
		if v := c.get(slow); len(v) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no se actualizo")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if calls != 1 {
		t.Fatalf("llamadas: %d", calls)
	}
}
