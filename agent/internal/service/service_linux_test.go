package service

import (
	"strings"
	"testing"
)

func TestUnitFileQuoting(t *testing.T) {
	u := unitFile("/usr/local/bin/power-agent", []string{"--node-id=nas", `--state-file=/x y/$HOME"%`})
	want := `ExecStart="/usr/local/bin/power-agent" run "--node-id=nas" "--state-file=/x y/$$HOME\"%%"`
	if !strings.Contains(u, want) {
		t.Fatalf("ExecStart mal entrecomillado:\n%s", u)
	}
}
