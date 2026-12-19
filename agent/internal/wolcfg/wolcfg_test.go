package wolcfg

import "testing"

func TestSummarize(t *testing.T) {
	eth := func(sup string, en, lan bool) Iface {
		return Iface{Kind: "ethernet", Supported: sup, Enabled: en, LAN: lan}
	}
	cases := []struct {
		name string
		ifs  []Iface
		want string
	}{
		{"sin interfaces", nil, Unknown},
		{"LAN activada", []Iface{eth("yes", true, true)}, On},
		{"LAN desactivada", []Iface{eth("yes", false, true)}, Off},
		{"LAN sin soporte", []Iface{eth("no", false, true)}, Unsupported},
		{"LAN desconocida", []Iface{eth("unknown", false, true)}, Unknown},
		// Solo cuenta la interfaz de la LAN: la Ethernet desconectada no sirve para despertar.
		{"Wi-Fi LAN sin soporte, Ethernet fuera", []Iface{eth("yes", true, false), {Kind: "wifi", Supported: "no", LAN: true}}, Unsupported},
		{"sin LAN: se miran todas", []Iface{eth("no", false, false), eth("yes", false, false)}, Off},
		{"dos LAN, una activada", []Iface{eth("yes", false, true), eth("yes", true, true)}, On},
	}
	for _, c := range cases {
		if got := summarize(c.ifs); got != c.want {
			t.Errorf("%s: %s, esperado %s", c.name, got, c.want)
		}
	}
}

func TestMonitorNil(t *testing.T) {
	var m *Monitor
	if m.State() != Unknown {
		t.Fatal("monitor nil")
	}
	if !ValidState(On) || ValidState("hack") || ValidState("") {
		t.Fatal("ValidState")
	}
}

func TestCableHint(t *testing.T) {
	old := check
	defer func() { check = old }()
	check = func() Status {
		return Status{Ifaces: []Iface{{Name: "eth0", Kind: "ethernet", Supported: "yes"},
			{Name: "wlan0", Kind: "wifi", Supported: "no", LAN: true}}}
	}
	st := Check()
	if st.State != Unsupported || len(st.Notes) == 0 || st.Notes[0][:4] != "eth0" {
		t.Fatalf("%+v", st)
	}
}
