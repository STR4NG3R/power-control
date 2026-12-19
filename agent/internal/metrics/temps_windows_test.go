package metrics

import "testing"

func TestParseWinDisks(t *testing.T) {
	ts := parseWinDisks([]byte(`[{"Name":"Samsung SSD 970","Temp":41,"Max":70},{"Name":"USB","Temp":null,"Max":null}]`))
	if len(ts) != 1 || ts[0].C != 41 || ts[0].Crit != 70 || ts[0].Group != GroupDisk {
		t.Fatalf("%+v", ts)
	}
	if one := parseWinDisks([]byte(`{"Name":"WD","Temp":33,"Max":0}`)); len(one) != 1 {
		t.Fatalf("un disco: %+v", one)
	}
}
