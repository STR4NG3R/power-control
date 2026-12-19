package metrics

import "os"

// macOS: smartctl (brew install smartmontools) como root.
func diskTemps() []Temp {
	if os.Geteuid() != 0 {
		return nil
	}
	return smartTemps(nil)
}
