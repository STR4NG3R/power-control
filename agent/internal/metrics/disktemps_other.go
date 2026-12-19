//go:build !linux && !darwin && !windows

package metrics

func diskTemps() []Temp { return nil }
