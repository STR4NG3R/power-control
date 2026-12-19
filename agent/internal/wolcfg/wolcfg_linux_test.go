package wolcfg

import "testing"

const iwInfo = `Wiphy phy0
	wiphy index: 0
	Supported Ciphers:
		* WEP40 (00-0f-ac:1)
	WoWLAN support:
		 * wake up on disconnect
		 * wake up on magic packet
		 * wake up on pattern match, up to 20 patterns of 16-128 bytes,
		   maximum packet offset 0 bytes
		 * can do GTK rekeying
	software interface modes (can always be added):
		 * AP/VLAN
`

const iwNoMagic = `Wiphy phy1
	WoWLAN support:
		 * wake up on disconnect
	software interface modes (can always be added):
		 * monitor
	magic packet is mentioned here but outside the section
`

func TestParseIw(t *testing.T) {
	if !parseIwSupport(iwInfo) {
		t.Error("soporte no detectado")
	}
	if parseIwSupport(iwNoMagic) || parseIwSupport("Wiphy phy2\n") {
		t.Error("soporte falso")
	}
	if parseIwEnabled("WoWLAN is disabled.\n") {
		t.Error("disabled leido como activado")
	}
	if !parseIwEnabled("WoWLAN is enabled:\n * wake up on magic packet\n") {
		t.Error("enabled no detectado")
	}
	if parseIwEnabled("WoWLAN is enabled:\n * wake up on disconnect\n") {
		t.Error("enabled sin magic packet")
	}
}

func TestPhysicalOnRealSystem(t *testing.T) {
	for _, i := range physical() {
		if i.Kind != "ethernet" && i.Kind != "wifi" {
			t.Errorf("%s: tipo %q", i.Name, i.Kind)
		}
		for _, bad := range []string{"docker", "veth", "br-", "lo", "tailscale"} {
			if len(i.Name) >= len(bad) && i.Name[:len(bad)] == bad {
				t.Errorf("interfaz virtual incluida: %s", i.Name)
			}
		}
	}
	st := Check()
	if !ValidState(st.State) || st.Ifaces == nil || st.Notes == nil {
		t.Fatalf("Check: %+v", st)
	}
}
