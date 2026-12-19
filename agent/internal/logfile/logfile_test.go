package logfile

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRotatesBySize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "agent.log")
	l, err := Open(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	line := bytes.Repeat([]byte("x"), 39)
	line = append(line, '\n') // 40 bytes
	for i := 0; i < 7; i++ {
		if _, err := l.Write(line); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()
	cur, _ := os.ReadFile(path)
	old, _ := os.ReadFile(path + ".1")
	// 7 lineas de 40 con tope 100: rota cada 2 lineas -> actual 1 linea, .1 con 2.
	if len(cur) != 40 || len(old) != 80 {
		t.Fatalf("actual=%d .1=%d", len(cur), len(old))
	}
}

func TestAppendsAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.log")
	for i := 0; i < 2; i++ {
		l, err := Open(path, 0)
		if err != nil {
			t.Fatal(err)
		}
		l.Write([]byte("hola\n"))
		l.Close()
	}
	if b, _ := os.ReadFile(path); string(b) != "hola\nhola\n" {
		t.Fatalf("%q", b)
	}
}
