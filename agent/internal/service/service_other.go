//go:build !linux && !darwin && !windows

package service

import "errors"

func DefaultPaths() Paths {
	return Paths{Bin: "/usr/local/bin/power-agent", Token: "/etc/power-agent.token", State: "/var/db/power-agent.json",
		Config: "/etc/power-agent.json", Auth: "/etc/power-agent.auth"}
}

func Install(InstallOptions) error { return errors.New("instalacion no soportada en este sistema") }
func Uninstall(bool) error         { return errors.New("instalacion no soportada en este sistema") }
