package metrics

import "golang.org/x/sys/unix"

func model() string {
	m, _ := unix.Sysctl("hw.model")
	return m
}
