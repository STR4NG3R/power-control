package power

import (
	"sync"
	"testing"
	"time"
)

func TestScheduleOneAtATime(t *testing.T) {
	var mu sync.Mutex
	var got []string
	release := make(chan struct{})
	e := &Executor{Run: func(a string) error {
		<-release
		mu.Lock()
		got = append(got, a)
		mu.Unlock()
		return nil
	}}
	if ok, err := e.Schedule(Suspend, "t"); !ok || err != nil {
		t.Fatalf("primera: %v %v", ok, err)
	}
	if ok, _ := e.Schedule(Shutdown, "t"); ok {
		t.Fatal("acepto una segunda accion mientras hay una en curso")
	}
	close(release)
	deadline := time.Now().Add(time.Second)
	for {
		if ok, _ := e.Schedule(Suspend, "t"); ok {
			break // tras suspender y despertar se permite otra
		}
		if time.Now().After(deadline) {
			t.Fatal("no se libero")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := e.Schedule("reboot", "t"); err == nil {
		t.Fatal("accion desconocida aceptada")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 || got[0] != Suspend {
		t.Fatalf("acciones: %v", got)
	}
}

func TestDryRunNeverRuns(t *testing.T) {
	e := &Executor{DryRun: true, Run: func(string) error { t.Error("ejecuto en dry-run"); return nil }}
	e.Schedule(Shutdown, "t")
	time.Sleep(20 * time.Millisecond)
}
