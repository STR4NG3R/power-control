// Package power ejecuta apagado y suspension del sistema local.
package power

import (
	"fmt"
	"log/slog"
	"sync"
	"time"
)

const (
	Shutdown = "shutdown"
	Suspend  = "suspend"
)

// Valid dice si a es una accion conocida.
func Valid(a string) bool { return a == Shutdown || a == Suspend }

// Executor ejecuta una accion a la vez, con un pequeno retardo para que la
// respuesta HTTP salga antes de que el sistema se apague.
type Executor struct {
	DryRun bool
	Delay  time.Duration
	Log    *slog.Logger
	// Run sustituye la accion real (pruebas). nil = accion del sistema.
	Run func(action string) error

	mu   sync.Mutex
	busy bool
}

// Schedule programa la accion. Devuelve false si ya hay una en curso.
func (e *Executor) Schedule(action, requester string) (bool, error) {
	if !Valid(action) {
		return false, fmt.Errorf("accion desconocida: %q", action)
	}
	e.mu.Lock()
	if e.busy {
		e.mu.Unlock()
		return false, nil
	}
	e.busy = true
	e.mu.Unlock()
	log := e.Log
	if log == nil {
		log = slog.Default()
	}
	log.Warn("accion de energia solicitada", "action", action, "by", requester, "dry_run", e.DryRun)
	go func() {
		time.Sleep(e.Delay)
		var err error
		switch {
		case e.DryRun:
			log.Warn("DRY-RUN: aqui se ejecutaria la accion", "action", action)
		case e.Run != nil:
			err = e.Run(action)
		default:
			err = run(action)
		}
		if err != nil {
			log.Error("fallo la accion de energia", "action", action, "err", err)
		}
		// Tras suspender (o en dry-run) el sistema sigue vivo: permitir otra accion.
		e.mu.Lock()
		e.busy = false
		e.mu.Unlock()
	}()
	return true, nil
}
