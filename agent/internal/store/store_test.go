package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestPersistAndKeepMAC(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "nodes.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Upsert(Node{ID: "nas", Role: "agent", IP: "192.168.100.10", Port: 8765, MAC: "86:2d:63:37:6c:c3",
		LastSeen: time.Now()}) {
		t.Fatal("deberia ser nuevo")
	}
	// Una respuesta posterior sin MAC (agente Python / ESP32) no borra la aprendida.
	if s.Upsert(Node{ID: "nas", Role: "agent", IP: "192.168.100.11", Port: 8765}) {
		t.Fatal("no deberia ser nuevo")
	}
	s.Upsert(Node{ID: "esp", Role: "controller", IP: "192.168.100.5", Port: 80})
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(path)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("permisos %v", st.Mode().Perm())
		}
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	n, ok := s2.Get("nas")
	if !ok || n.MAC != "86:2d:63:37:6c:c3" || n.IP != "192.168.100.11" {
		t.Fatalf("recargado: %+v", n)
	}
	if l := s2.List(); len(l) != 2 || l[0].ID != "esp" {
		t.Fatalf("orden (ESP32 primero): %+v", l)
	}
	if !s2.Delete("nas") || s2.Delete("nas") {
		t.Fatal("Delete")
	}
}

func TestOpenCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nodes.json")
	os.WriteFile(path, []byte("{no json"), 0o600)
	if _, err := Open(path); err == nil {
		t.Fatal("deberia fallar con JSON invalido")
	}
}
