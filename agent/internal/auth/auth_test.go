package auth

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if DefaultIterations < 600_000 {
		panic("DefaultIterations por debajo de la recomendacion OWASP")
	}
	Iterations = 10_000 // las pruebas no necesitan un hash lento
	os.Exit(m.Run())
}

func TestRoundTrip(t *testing.T) {
	c, err := New("admin", "clave-segura-123")
	if err != nil {
		t.Fatal(err)
	}
	line := c.Line()
	if strings.Contains(line, "clave-segura-123") || !strings.HasPrefix(line, fmt.Sprintf("admin:pbkdf2_sha256$%d$", Iterations)) {
		t.Fatalf("linea: %q", line)
	}
	p, err := Parse(line)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Verify("admin", "clave-segura-123") {
		t.Fatal("contrasena correcta rechazada")
	}
	for _, bad := range [][2]string{{"admin", "clave-segura-124"}, {"Admin", "clave-segura-123"}, {"", ""},
		{"admin", strings.Repeat("x", 5000)}} {
		if p.Verify(bad[0], bad[1]) {
			t.Errorf("aceptado: %q", bad)
		}
	}
	// Dos hashes de la misma contrasena difieren (salt aleatorio).
	c2, _ := New("admin", "clave-segura-123")
	if c2.Line() == line {
		t.Fatal("salt repetido")
	}
}

func TestRules(t *testing.T) {
	for _, c := range [][2]string{{"admin", "corta"}, {"admin", "ADMIN"}, {"clave-larga", "CLAVE-LARGA"},
		{"bad user", "clave-segura-123"}, {"", "clave-segura-123"}, {"admin", strings.Repeat("a", MaxPassword+1)},
		{"admin", "\xff\xfe\xfdclavexx"}} {
		if _, err := New(c[0], c[1]); err == nil {
			t.Errorf("aceptado: %q", c)
		}
	}
	if _, err := New("admin", "ñandú-ñandú"); err != nil { // 11 caracteres, no bytes
		t.Errorf("UTF-8: %v", err)
	}
}

func TestParseRejects(t *testing.T) {
	good, _ := New("admin", "clave-segura-123")
	parts := strings.SplitN(strings.TrimSpace(good.Line()), "$", 4)
	for name, l := range map[string]string{
		"vacio":       "",
		"sin user":    ":" + strings.Join(parts, "$")[len("admin:"):],
		"algoritmo":   strings.Replace(good.Line(), "pbkdf2_sha256", "md5", 1),
		"iteraciones": strings.Replace(good.Line(), fmt.Sprintf("$%d$", Iterations), "$10$", 1),
		"hash corto":  strings.Join(parts[:3], "$") + "$abcd",
	} {
		if _, err := Parse(l); err == nil {
			t.Errorf("%s: aceptado", name)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(filepath.Join(dir, "nope")); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("sin archivo: %v", err)
	}
	p := filepath.Join(dir, "auth")
	c, _ := New("admin", "clave-segura-123")
	os.WriteFile(p, []byte(c.Line()), 0o600)
	l, err := Load(p)
	if err != nil || !l.Verify("admin", "clave-segura-123") {
		t.Fatalf("Load: %v", err)
	}
	os.WriteFile(p, []byte("basura"), 0o600)
	if _, err := Load(p); err == nil || errors.Is(err, ErrNotConfigured) {
		t.Fatalf("corrupto: %v", err)
	}
}
