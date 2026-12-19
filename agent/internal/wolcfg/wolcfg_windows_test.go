package wolcfg

import "testing"

func TestParseAdapters(t *testing.T) {
	one := `{"Name":"Ethernet","Desc":"Realtek PCIe GbE","Mac":"2C-F0-5D-11-22-33","Media":"802.3","Magic":"Enabled"}`
	a, err := parseAdapters([]byte(one))
	if err != nil || len(a) != 1 || a[0].Magic != "Enabled" || normMAC(a[0].MAC) != "2c:f0:5d:11:22:33" {
		t.Fatalf("%v %v", a, err)
	}
	many := `[` + one + `,{"Name":"Wi-Fi","Desc":"Intel AX200","Mac":"AA-BB-CC-DD-EE-FF","Media":"Native 802.11","Magic":"Unsupported"}]`
	a, err = parseAdapters([]byte(many))
	if err != nil || len(a) != 2 || a[1].Magic != "Unsupported" {
		t.Fatalf("%v %v", a, err)
	}
	if a, err := parseAdapters([]byte("  ")); err != nil || len(a) != 0 {
		t.Fatal("vacio")
	}
	if psQuote("it's") != "'it''s'" {
		t.Fatal("psQuote")
	}
	st := Check() // en el runner de Windows: no debe fallar
	if !ValidState(st.State) {
		t.Fatalf("%+v", st)
	}
}
