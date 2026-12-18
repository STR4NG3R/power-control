//go:build !linux

package metrics

import "net"

func cpuFreq() []CPUFreq { return []CPUFreq{} }

func ifaceStates() map[string]string {
	out := map[string]string{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp != 0 {
			out[i.Name] = "up"
		} else {
			out[i.Name] = "down"
		}
	}
	return out
}
