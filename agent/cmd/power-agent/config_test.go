package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func parseInstall(t *testing.T, args ...string) *runOpts {
	t.Helper()
	o := newRunFlags("install")
	o.fs.String("token-from", "", "")
	o.fs.Bool("rotate-token", false, "")
	o.fs.Bool("reset-options", false, "")
	if err := o.fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return o
}

// effective aplica cfg como lo hace "run" y devuelve las opciones resultantes.
func effective(t *testing.T, cfg Config, args ...string) *runOpts {
	t.Helper()
	o := newRunFlags("run")
	if err := o.fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	if err := applyConfig(o.fs, cfg, visited(o.fs)); err != nil {
		t.Fatal(err)
	}
	if err := o.validate(); err != nil {
		t.Fatal(err)
	}
	return o
}

func TestInstallKeepsPreviousOptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")

	// Primera instalacion.
	first := mergeConfig(Config{}, parseInstall(t, "--actions", "suspend", "--node-id", "mac-mini",
		"--lan-cidr", "10.8.0.0/24", "--token-from", "/tmp/x", "--rotate-token").fs)
	if _, bad := first["token-from"]; bad {
		t.Fatal("se guardo una opcion solo de install")
	}
	if err := saveConfig(path, first); err != nil {
		t.Fatal(err)
	}

	// Actualizacion sin opciones: todo se conserva.
	old, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	upd := mergeConfig(old, parseInstall(t).fs)
	e := effective(t, upd)
	if *e.actions != "suspend" || *e.nodeID != "mac-mini" || !reflect.DeepEqual([]string(e.lanCIDRs), []string{"10.8.0.0/24"}) {
		t.Fatalf("no se conservaron: actions=%s node=%s cidr=%v", *e.actions, *e.nodeID, e.lanCIDRs)
	}

	// Cambiar una opcion conserva las demas; una repetible se reemplaza entera.
	upd = mergeConfig(upd, parseInstall(t, "--actions", "shutdown,suspend", "--lan-cidr", "10.9.0.0/24").fs)
	e = effective(t, upd)
	if *e.actions != "shutdown,suspend" || *e.nodeID != "mac-mini" ||
		!reflect.DeepEqual([]string(e.lanCIDRs), []string{"10.9.0.0/24"}) {
		t.Fatalf("cambio parcial: actions=%s node=%s cidr=%v", *e.actions, *e.nodeID, e.lanCIDRs)
	}
}

func TestCommandLineOverridesConfig(t *testing.T) {
	cfg := Config{"actions": "suspend", "node-id": "nas", "dry-run": "true"}
	e := effective(t, cfg, "--node-id", "otro", "--dry-run=false")
	if *e.nodeID != "otro" || *e.dryRun || *e.actions != "suspend" {
		t.Fatalf("node=%s dry=%v actions=%s", *e.nodeID, *e.dryRun, *e.actions)
	}
}

func TestConfigRepeatableNotDuplicated(t *testing.T) {
	cfg := Config{"lan-cidr": []any{"10.8.0.0/24"}}
	e := effective(t, cfg, "--lan-cidr", "10.9.0.0/24")
	if !reflect.DeepEqual([]string(e.lanCIDRs), []string{"10.9.0.0/24"}) {
		t.Fatalf("lan-cidr = %v", e.lanCIDRs)
	}
}

func TestConfigRejectsBadValues(t *testing.T) {
	for name, cfg := range map[string]Config{
		"desconocida":  {"no-existe": "x"},
		"solo install": {"token-from": "/x"},
		"tipo":         {"actions": map[string]any{}},
		"puerto":       {"lan-port": "abc"},
		"lista mixta":  {"lan-cidr": []any{1.0}},
		"recursiva":    {"config": "/otra"},
	} {
		o := newRunFlags("run")
		if err := applyConfig(o.fs, cfg, nil); err == nil {
			t.Errorf("%s: aceptada", name)
		}
	}
	// Valores que el flag acepta pero validate rechaza.
	o := newRunFlags("run")
	if err := applyConfig(o.fs, Config{"actions": "reboot"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := o.validate(); err == nil || !strings.Contains(err.Error(), "reboot") {
		t.Fatalf("validate: %v", err)
	}
}

func TestLoadConfigMissingIsEmpty(t *testing.T) {
	c, err := loadConfig(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil || len(c) != 0 {
		t.Fatalf("%v %v", c, err)
	}
}

func TestNumbersFromHandEditedConfig(t *testing.T) {
	// Alguien edita el JSON a mano y escribe el puerto como numero.
	e := effective(t, Config{"local-port": 9000.0, "dry-run": true})
	if *e.localPort != 9000 || !*e.dryRun {
		t.Fatalf("port=%d dry=%v", *e.localPort, *e.dryRun)
	}
}
