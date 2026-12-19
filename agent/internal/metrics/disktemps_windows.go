package metrics

import (
	"encoding/json"
	"strings"
	"time"
)

var winDiskCache = cached{ttl: 5 * time.Minute}

const psDiskTemps = `[Console]::OutputEncoding=[Text.Encoding]::UTF8
@(Get-PhysicalDisk | ForEach-Object {
  $c = $_ | Get-StorageReliabilityCounter -ErrorAction SilentlyContinue
  [pscustomobject]@{Name=$_.FriendlyName; Temp=$c.Temperature; Max=$c.TemperatureMax}
}) | ConvertTo-Json -Compress`

type winDisk struct {
	Name string   `json:"Name"`
	Temp *float64 `json:"Temp"`
	Max  *float64 `json:"Max"`
}

// Windows: contadores de fiabilidad de almacenamiento (requiere administrador;
// el servicio corre como SYSTEM). Si hay smartctl, tambien se usa.
func diskTemps() []Temp {
	return winDiskCache.get(func() []Temp {
		out, err := runJSON(20*time.Second, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", psDiskTemps)
		var t []Temp
		if err == nil {
			t = parseWinDisks(out)
		}
		if len(t) == 0 {
			t = smartTemps(nil)
		}
		return t
	})
}

func parseWinDisks(b []byte) []Temp {
	s := strings.TrimSpace(string(b))
	if strings.HasPrefix(s, "{") {
		s = "[" + s + "]"
	}
	var ds []winDisk
	if json.Unmarshal([]byte(s), &ds) != nil {
		return nil
	}
	var out []Temp
	for _, d := range ds {
		if d.Temp == nil || *d.Temp <= 0 {
			continue
		}
		t := Temp{Name: d.Name, Group: GroupDisk, C: *d.Temp}
		if d.Max != nil && *d.Max > *d.Temp {
			t.Crit = *d.Max
		}
		out = append(out, t)
	}
	return out
}
