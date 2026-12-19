// Package wolcfg detecta si este equipo puede despertar por Wake-on-LAN, lo
// activa cuando es posible y explica que falta cuando no.
//
// Lo que se puede comprobar desde el sistema operativo es la tarjeta de red y su
// driver. La BIOS/UEFI (necesaria para despertar desde apagado) no es visible:
// se avisa en las notas.
package wolcfg

import (
	"sync"
	"time"
)

// Estados resumidos, los que se anuncian a los demas nodos.
const (
	On          = "on"          // la interfaz de la LAN despierta con paquete magico
	Off         = "off"         // soportado pero desactivado
	Unsupported = "unsupported" // ninguna interfaz de la LAN lo soporta
	Unknown     = "unknown"     // no se pudo comprobar (p. ej. sin permisos)
)

// Iface es el estado de WoL de una interfaz fisica.
type Iface struct {
	Name      string `json:"name"`
	MAC       string `json:"mac,omitempty"`
	Kind      string `json:"kind"`             // ethernet | wifi
	LAN       bool   `json:"lan"`              // conectada a la LAN (su MAC es la que aprenden los demas)
	Supported string `json:"supported"`        // yes | no | unknown
	Enabled   bool   `json:"enabled"`          // paquete magico activado
	Wakeup    string `json:"wakeup,omitempty"` // Linux: device/power/wakeup (enabled/disabled)
	Note      string `json:"note,omitempty"`
}

// Status es el resultado de la deteccion.
type Status struct {
	State   string    `json:"state"`
	Ifaces  []Iface   `json:"ifaces"`
	Notes   []string  `json:"notes"`
	Checked time.Time `json:"checked"`
}

// summarize calcula State a partir de las interfaces de la LAN (o de todas si
// ninguna esta en la LAN).
func summarize(ifs []Iface) string {
	pick := []Iface{}
	for _, i := range ifs {
		if i.LAN {
			pick = append(pick, i)
		}
	}
	if len(pick) == 0 {
		pick = ifs
	}
	if len(pick) == 0 {
		return Unknown
	}
	state := Unsupported
	for _, i := range pick {
		switch {
		case i.Supported == "yes" && i.Enabled:
			return On
		case i.Supported == "yes":
			state = Off
		case i.Supported == "unknown" && state == Unsupported:
			state = Unknown
		}
	}
	return state
}

// Check detecta el estado actual.
func Check() Status {
	st := check()
	st.State = summarize(st.Ifaces)
	if st.State != On && st.State != Off {
		// La interfaz de la LAN no sirve, pero otra si: sugerir el cable.
		for _, i := range st.Ifaces {
			if !i.LAN && i.Supported == "yes" && i.Kind == "ethernet" {
				st.Notes = append([]string{i.Name + " (Ethernet) si soporta Wake-on-LAN: conecta este equipo por cable para poder encenderlo por red."}, st.Notes...)
				break
			}
		}
	}
	st.Checked = time.Now()
	if st.Ifaces == nil {
		st.Ifaces = []Iface{}
	}
	if st.Notes == nil {
		st.Notes = []string{}
	}
	return st
}

// Enable activa el paquete magico en las interfaces que lo soportan y devuelve
// el estado resultante y lo que se hizo. Requiere root / administrador.
func Enable() (Status, []string, error) {
	done, err := enable()
	return Check(), done, err
}

// Monitor mantiene el ultimo estado conocido para el dashboard y el
// descubrimiento. Con Keep=true reactiva WoL si algo lo desactiva (Linux: el
// driver lo olvida al reiniciar o recargar el modulo).
type Monitor struct {
	Keep     bool
	Interval time.Duration
	Log      func(msg string, args ...any)

	mu sync.Mutex
	st Status
}

func (m *Monitor) Start() {
	if m.Interval == 0 {
		m.Interval = 10 * time.Minute
	}
	m.refresh()
	go func() {
		for range time.Tick(m.Interval) {
			m.refresh()
		}
	}()
}

// SetKeep activa o desactiva la reactivacion automatica.
func (m *Monitor) SetKeep(v bool) {
	m.mu.Lock()
	m.Keep = v
	m.mu.Unlock()
}

func (m *Monitor) refresh() {
	m.mu.Lock()
	keep := m.Keep
	m.mu.Unlock()
	st := Check()
	if keep && st.State == Off {
		if s2, done, err := Enable(); err == nil {
			st = s2
			if m.Log != nil && len(done) > 0 {
				m.Log("Wake-on-LAN reactivado", "cambios", done)
			}
		} else if m.Log != nil {
			m.Log("no se pudo reactivar Wake-on-LAN", "err", err)
		}
	}
	m.mu.Lock()
	m.st = st
	m.mu.Unlock()
}

// Refresh vuelve a comprobar ahora (tras activar desde el dashboard).
func (m *Monitor) Refresh() Status {
	m.refresh()
	return m.Status()
}

func (m *Monitor) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st
}

// State es el estado resumido; Unknown si el monitor es nil o no arranco.
func (m *Monitor) State() string {
	if m == nil {
		return Unknown
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.State == "" {
		return Unknown
	}
	return m.st.State
}

// ValidState dice si s es uno de los estados anunciables.
func ValidState(s string) bool {
	return s == On || s == Off || s == Unsupported || s == Unknown
}
