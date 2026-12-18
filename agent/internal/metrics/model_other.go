//go:build !linux && !darwin && !windows

package metrics

func model() string { return "" }
