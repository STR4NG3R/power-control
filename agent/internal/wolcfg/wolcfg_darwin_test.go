package wolcfg

import "testing"

func TestParsePmset(t *testing.T) {
	cap := "Capabilities for AC Power:\n displaysleep\n disksleep\n sleep\n womp\n ttyskeepawake\n"
	if !parsePmsetCap(cap) || parsePmsetCap("Capabilities for AC Power:\n sleep\n") {
		t.Fatal("cap")
	}
	if !parsePmsetWomp("System-wide power settings:\n womp                 1\n sleep 1\n") {
		t.Fatal("womp 1")
	}
	if parsePmsetWomp(" womp                 0\n") || parsePmsetWomp("") {
		t.Fatal("womp 0")
	}
	ports := parseHardwarePorts("Hardware Port: Ethernet\nDevice: en0\nEthernet Address: 1c:f6\n\nHardware Port: Wi-Fi\nDevice: en1\n")
	if ports["en0"] != "Ethernet" || ports["en1"] != "Wi-Fi" {
		t.Fatalf("%v", ports)
	}
	st := Check() // en el runner de macOS: no debe fallar
	if !ValidState(st.State) {
		t.Fatalf("%+v", st)
	}
}
