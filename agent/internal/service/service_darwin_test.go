package service

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestPlistIsValidXML(t *testing.T) {
	p := plist("/usr/local/bin/power-agent", []string{"--node-id=mac-mini", "--state-file=/a & <b>"})
	d := xml.NewDecoder(strings.NewReader(p))
	for {
		if _, err := d.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("plist invalido: %v\n%s", err, p)
		}
	}
	if !strings.Contains(p, "<string>--state-file=/a &amp; &lt;b&gt;</string>") {
		t.Fatalf("argumento sin escapar:\n%s", p)
	}
}
