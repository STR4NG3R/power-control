package server

import (
	"os"
	"testing"

	"power-control/agent/internal/auth"
)

func TestMain(m *testing.M) {
	auth.Iterations = 10_000 // las pruebas no necesitan un hash lento
	os.Exit(m.Run())
}
