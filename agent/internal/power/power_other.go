//go:build !linux && !darwin && !windows

package power

import "errors"

func run(string) error { return errors.New("sistema operativo no soportado") }
