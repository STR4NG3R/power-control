//go:build !linux

package metrics

import (
	"context"

	"github.com/shirou/gopsutil/v4/sensors"
)

func temps() []Temp {
	out := []Temp{}
	ts, _ := sensors.TemperaturesWithContext(context.Background())
	seen := map[string]bool{}
	for _, t := range ts {
		if t.Temperature <= -40 || t.Temperature > 150 || t.Temperature == 0 || seen[t.SensorKey] {
			continue
		}
		seen[t.SensorKey] = true
		x := Temp{Name: t.SensorKey, Group: classify(t.SensorKey), C: round1(t.Temperature)}
		if t.High > t.Temperature && t.High < 200 {
			x.High = t.High
		}
		if t.Critical > t.Temperature && t.Critical < 200 {
			x.Crit = t.Critical
		}
		out = append(out, x)
	}
	if len(out) > 40 { // macOS expone decenas de sensores SMC
		out = out[:40]
	}
	out = append(out, diskTemps()...)
	out = append(out, nvidiaTemps()...)
	sortTemps(out)
	return out
}
