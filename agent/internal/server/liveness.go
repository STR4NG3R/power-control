package server

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"power-control/agent/internal/store"
)

// Estado en vivo de los nodos.
//
// El descubrimiento solo dice "visto hace X s"; con eso, un nodo recien apagado
// seguiria "online" hasta 75 s. Aqui se consulta /health:
//   - cada LiveEvery (10 s) a los nodos online, para notar apagados de cualquier
//     origen (otro dashboard, el boton fisico, el rele del ESP32);
//   - cada ProbeEvery (2 s) a los nodos con una accion en curso (encender,
//     apagar, suspender), hasta que cambian de estado o se agota el tiempo.

const (
	TransWake     = "waking"
	TransShutdown = "shutting_down"
	TransSuspend  = "suspending"
)

var transTimeout = map[string]time.Duration{
	TransWake:     4 * time.Minute, // arranque completo de una placa ARM
	TransShutdown: 3 * time.Minute,
	TransSuspend:  2 * time.Minute,
}

type transition struct {
	kind  string
	since time.Time
}

type liveness struct {
	mu      sync.Mutex
	trans   map[string]transition
	offAt   map[string]time.Time // confirmado sin respuesta en este momento
	fails   map[string]int       // fallos seguidos de /health
	results map[string]result    // ultimo resultado de una accion (para el dashboard)
}

type result struct {
	msg string
	ok  bool
	at  time.Time
}

func (s *Server) live() *liveness {
	s.liveOnce.Do(func() {
		s.liveState = &liveness{trans: map[string]transition{}, offAt: map[string]time.Time{},
			fails: map[string]int{}, results: map[string]result{}}
	})
	return s.liveState
}

// online combina el descubrimiento con las consultas a /health.
func (s *Server) online(n store.Node) bool {
	l := s.live()
	l.mu.Lock()
	off, ok := l.offAt[n.ID]
	l.mu.Unlock()
	if ok && !n.LastSeen.After(off) {
		return false // dejo de responder y no ha vuelto a anunciarse
	}
	return s.Disc.Online(n)
}

func (s *Server) transitionOf(id string) (transition, bool) {
	l := s.live()
	l.mu.Lock()
	defer l.mu.Unlock()
	t, ok := l.trans[id]
	return t, ok
}

func (s *Server) lastResult(id string) (result, bool) {
	l := s.live()
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.results[id]
	if ok && time.Since(r.at) > 5*time.Minute {
		delete(l.results, id)
		return result{}, false
	}
	return r, ok
}

// startTransition marca la accion y lanza su seguimiento.
func (s *Server) startTransition(n store.Node, kind string) {
	l := s.live()
	l.mu.Lock()
	l.trans[n.ID] = transition{kind: kind, since: time.Now()}
	delete(l.results, n.ID)
	l.mu.Unlock()
	go s.follow(n, kind)
}

func (s *Server) finish(id, kind, msg string, ok bool) {
	l := s.live()
	l.mu.Lock()
	if t, cur := l.trans[id]; cur && t.kind == kind {
		delete(l.trans, id)
		l.results[id] = result{msg: msg, ok: ok, at: time.Now()}
	}
	l.mu.Unlock()
	s.Log.Info("accion terminada", "node", id, "action", kind, "ok", ok, "msg", msg)
}

func (s *Server) follow(n store.Node, kind string) {
	every := s.ProbeEvery
	if every <= 0 {
		every = 2 * time.Second
	}
	deadline := time.Now().Add(transTimeout[kind])
	downs := 0
	for time.Now().Before(deadline) {
		time.Sleep(every)
		if t, ok := s.transitionOf(n.ID); !ok || t.kind != kind {
			return // reemplazada por otra accion
		}
		cur, ok := s.Store.Get(n.ID)
		if !ok {
			s.finish(n.ID, kind, "", false)
			return
		}
		up := s.probe(cur)
		switch kind {
		case TransWake:
			if up {
				s.markUp(cur)
				s.finish(n.ID, kind, "encendido", true)
				return
			}
		default:
			// Dos fallos seguidos: evita marcarlo apagado por un paquete perdido.
			if up {
				downs = 0
				continue
			}
			if downs++; downs >= 2 {
				s.markDown(n.ID)
				msg := "apagado"
				if kind == TransSuspend {
					msg = "suspendido"
				}
				s.finish(n.ID, kind, msg, true)
				return
			}
		}
	}
	switch kind {
	case TransWake:
		s.finish(n.ID, kind, "no respondio tras "+transTimeout[kind].String()+": revisa su Wake-on-LAN", false)
	default:
		s.finish(n.ID, kind, "sigue respondiendo tras "+transTimeout[kind].String(), false)
	}
}

// probe consulta GET /health del agente (2 s maximo).
func (s *Server) probe(n store.Node) bool {
	ip := net.ParseIP(n.IP)
	if ip == nil || n.Port < 1 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	url := "http://" + net.JoinHostPort(ip.String(), strconv.Itoa(n.Port)) + "/health"
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return false
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

func (s *Server) markDown(id string) {
	l := s.live()
	l.mu.Lock()
	l.offAt[id] = time.Now()
	l.fails[id] = 0
	l.mu.Unlock()
}

// markUp: respondio a /health; cuenta como visto ahora.
func (s *Server) markUp(n store.Node) {
	l := s.live()
	l.mu.Lock()
	delete(l.offAt, n.ID)
	l.fails[n.ID] = 0
	l.mu.Unlock()
	n.LastSeen = time.Now()
	s.Store.Upsert(n)
}

// StartLiveness comprueba cada LiveEvery a los agentes online.
func (s *Server) StartLiveness() {
	s.init()
	every := s.LiveEvery
	if every <= 0 {
		every = 10 * time.Second
	}
	go func() {
		for range time.Tick(every) {
			s.checkAll()
		}
	}()
}

func (s *Server) checkAll() {
	var wg sync.WaitGroup
	for _, n := range s.Store.List() {
		if n.Role != "agent" || !s.online(n) {
			continue
		}
		if _, busy := s.transitionOf(n.ID); busy {
			continue // ya lo sigue follow()
		}
		wg.Add(1)
		go func(n store.Node) {
			defer wg.Done()
			if s.probe(n) {
				s.markUp(n)
				return
			}
			l := s.live()
			l.mu.Lock()
			l.fails[n.ID]++
			down := l.fails[n.ID] >= 2
			l.mu.Unlock()
			if down {
				s.Log.Info("nodo sin respuesta", "node", n.ID)
				s.markDown(n.ID)
			}
		}(n)
	}
	wg.Wait()
}
