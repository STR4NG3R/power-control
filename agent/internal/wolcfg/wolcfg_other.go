//go:build !linux && !darwin && !windows

package wolcfg

import "errors"

var check = func() Status {
	return Status{Notes: []string{"deteccion de Wake-on-LAN no disponible en este sistema"}}
}

func enable() ([]string, error) { return nil, errors.New("no soportado en este sistema") }
