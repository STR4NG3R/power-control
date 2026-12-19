package metrics

import (
	"encoding/json"
	"testing"
	"time"
)

func TestSampleShape(t *testing.T) {
	c := New(time.Second, 5)
	c.sample()
	time.Sleep(200 * time.Millisecond)
	s := c.sample()
	if s.Static.CPUs < 1 || s.Memory.Total == 0 || s.Procs.Count == 0 || len(s.Procs.Top) == 0 || len(s.Procs.Top) > 5 {
		t.Fatalf("muestra incompleta: %+v", s)
	}
	b, _ := json.Marshal(s)
	var m map[string]any
	json.Unmarshal(b, &m)
	// Claves que espera el dashboard (mismas que el agente Python).
	for _, k := range []string{"static", "uptime_s", "load", "cpu", "cpufreq", "memory", "temps", "net", "disks",
		"diskio", "procs"} {
		if v, ok := m[k]; !ok || v == nil {
			t.Errorf("falta %q o es null", k)
		}
	}
}

func TestIdleUntilAccessed(t *testing.T) {
	c := New(10*time.Millisecond, 3)
	c.Start()
	defer c.Stop()
	time.Sleep(50 * time.Millisecond)
	if c.Snapshot() != nil {
		t.Fatal("muestreo sin que nadie lo pidiera")
	}
	deadline := time.Now().Add(3 * time.Second)
	for c.Snapshot() == nil {
		if time.Now().After(deadline) {
			t.Fatal("no empezo a muestrear tras pedirlo")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
