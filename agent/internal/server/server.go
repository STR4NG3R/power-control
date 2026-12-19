// Package server expone dos APIs HTTP:
//
//   - LAN (0.0.0.0:8765): solo acepta IPs de las redes locales. Rutas:
//     GET  /health            "ok" (sin auth; lo consulta el ESP32)
//     POST /shutdown          cabecera X-Token (compatibilidad con el ESP32)
//     GET  /v1/stats          firmada (proto.HTTPSignature)
//     POST /v1/power          firmada, {"action":"shutdown"|"suspend"}
//
//   - Local (127.0.0.1:8770): dashboard y API REST para este equipo; rechaza
//     cualquier peticion que no venga de loopback con Host/Origin propios.
package server

import (
	"bytes"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"power-control/agent/internal/discovery"
	"power-control/agent/internal/metrics"
	"power-control/agent/internal/netutil"
	"power-control/agent/internal/power"
	"power-control/agent/internal/proto"
	"power-control/agent/internal/store"
	"power-control/agent/internal/wolcfg"
)

const (
	maxBody      = 4 << 10
	maxStatsBody = 1 << 20
	clockSkew    = 60 * time.Second
	maxNonces    = 4096
)

var securityHeaders = map[string]string{
	"X-Content-Type-Options":       "nosniff",
	"X-Frame-Options":              "DENY",
	"Referrer-Policy":              "no-referrer",
	"Content-Security-Policy":      "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; form-action 'none'; base-uri 'none'",
	"Cache-Control":                "no-store",
	"Cross-Origin-Resource-Policy": "same-origin",
}

type Server struct {
	Self      discovery.Self
	Token     []byte
	Keys      proto.Keys
	Store     *store.Store
	Disc      *discovery.Discovery
	Metrics   *metrics.Collector
	Power     *power.Executor
	LocalPort int
	Sessions  *Sessions // login del dashboard
	WoL       *wolcfg.Monitor
	// OnWoLEnabled se llama tras activar WoL desde el dashboard (guarda wol-keep).
	OnWoLEnabled func()
	NoAuth       bool // sin login (solo pruebas / --no-auth)
	Log          *slog.Logger
	// Now permite fijar el reloj en pruebas.
	Now func() time.Time
	// Comprobacion de /health: nodos online y acciones en curso (0 = 10 s y 2 s).
	LiveEvery  time.Duration
	ProbeEvery time.Duration

	liveOnce  sync.Once
	liveState *liveness

	client  *http.Client
	nonceMu sync.Mutex
	nonces  map[string]time.Time
}

func (s *Server) init() {
	if s.Log == nil {
		s.Log = slog.Default()
	}
	if s.Now == nil {
		s.Now = time.Now
	}
	if s.client == nil {
		s.client = &http.Client{Timeout: 6 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if s.nonces == nil {
		s.nonces = map[string]time.Time{}
	}
}

func (s *Server) allowed(action string) bool {
	for _, a := range s.Self.Actions {
		if a == action {
			return true
		}
	}
	return false
}

func writeHeaders(w http.ResponseWriter) {
	for k, v := range securityHeaders {
		w.Header().Set(k, v)
	}
}

func writeText(w http.ResponseWriter, code int, msg string) {
	writeHeaders(w)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, msg+"\n")
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	writeHeaders(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeRawJSON(w http.ResponseWriter, code int, b []byte) {
	writeHeaders(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(b)
}

func remoteIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return nil
	}
	return net.ParseIP(host)
}

func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 8 << 10}
}

// ------------------------------------------------------------------ API LAN

// LANHandler devuelve el handler del puerto LAN.
func (s *Server) LANHandler() http.Handler {
	s.init()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { writeText(w, 200, "ok") })
	mux.HandleFunc("POST /shutdown", s.legacyShutdown)
	mux.HandleFunc("GET /v1/stats", s.signed(s.v1Stats))
	mux.HandleFunc("POST /v1/power", s.signed(s.v1Power))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeText(w, 404, "not found (el dashboard solo se sirve en http://127.0.0.1:"+
			strconv.Itoa(s.LocalPort)+"/ de cada equipo)")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := remoteIP(r)
		if ip == nil || !netutil.InLAN(ip) {
			s.Log.Debug("peticion LAN rechazada: origen fuera de la LAN", "from", r.RemoteAddr)
			writeText(w, 403, "forbidden")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// legacyShutdown mantiene el contrato del ESP32: POST /shutdown con X-Token.
// Siempre es un apagado real: despues el ESP32 corta la energia con el rele.
func (s *Server) legacyShutdown(w http.ResponseWriter, r *http.Request) {
	if !hmac.Equal([]byte(r.Header.Get("X-Token")), s.Token) {
		s.Log.Warn("token invalido en /shutdown", "from", r.RemoteAddr)
		writeText(w, 403, "forbidden")
		return
	}
	if !s.allowed(power.Shutdown) {
		writeText(w, 403, "shutdown not allowed on this node")
		return
	}
	ok, err := s.Power.Schedule(power.Shutdown, r.RemoteAddr)
	switch {
	case err != nil:
		writeText(w, 500, err.Error())
	case !ok:
		writeText(w, 200, "shutdown already scheduled")
	default:
		writeText(w, 200, "shutting down")
	}
}

// signed verifica la firma HMAC, la hora, el destino y el nonce (anti-replay).
func (s *Server) signed(next func(http.ResponseWriter, *http.Request, []byte)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			writeText(w, 413, "body too large")
			return
		}
		ts, err := strconv.ParseInt(r.Header.Get(proto.HeaderTime), 10, 64)
		nonce := r.Header.Get(proto.HeaderNonce)
		to := r.Header.Get(proto.HeaderTo)
		sig := r.Header.Get(proto.HeaderSignature)
		now := s.Now()
		if err != nil || !proto.NonceRE.MatchString(nonce) || to != s.Self.ID || len(sig) != 64 {
			writeText(w, 401, "unauthorized")
			return
		}
		if d := now.Sub(time.Unix(ts, 0)); d > clockSkew || d < -clockSkew {
			writeText(w, 401, "unauthorized (reloj desfasado; usa NTP)")
			return
		}
		want := proto.HTTPSignature(s.Keys.API, r.Method, r.URL.Path, to, ts, nonce, body)
		if !proto.EqualHex(sig, want) {
			s.Log.Warn("firma invalida", "from", r.RemoteAddr, "path", r.URL.Path)
			writeText(w, 401, "unauthorized")
			return
		}
		if !s.useNonce(nonce, now) {
			writeText(w, 401, "unauthorized (replay)")
			return
		}
		next(w, r, body)
	}
}

func (s *Server) useNonce(nonce string, now time.Time) bool {
	s.nonceMu.Lock()
	defer s.nonceMu.Unlock()
	for n, t := range s.nonces {
		if now.Sub(t) > 2*clockSkew {
			delete(s.nonces, n)
		}
	}
	if _, dup := s.nonces[nonce]; dup || len(s.nonces) >= maxNonces {
		return false
	}
	s.nonces[nonce] = now
	return true
}

func (s *Server) statsJSON() ([]byte, bool) {
	snap := s.Metrics.Snapshot()
	if snap == nil {
		return nil, false
	}
	b, err := json.Marshal(snap)
	return b, err == nil
}

func (s *Server) v1Stats(w http.ResponseWriter, r *http.Request, _ []byte) {
	b, ok := s.statsJSON()
	if !ok {
		writeText(w, 503, "warming up")
		return
	}
	writeRawJSON(w, 200, b)
}

type powerReq struct {
	Action string `json:"action"`
}

func (s *Server) v1Power(w http.ResponseWriter, r *http.Request, body []byte) {
	var req powerReq
	if err := json.Unmarshal(body, &req); err != nil || !power.Valid(req.Action) {
		writeText(w, 400, "bad request")
		return
	}
	s.runLocal(w, req.Action, "peer "+r.RemoteAddr)
}

func (s *Server) runLocal(w http.ResponseWriter, action, by string) {
	if !s.allowed(action) {
		writeJSON(w, 403, map[string]string{"error": "accion no permitida en este nodo: " + action})
		return
	}
	ok, err := s.Power.Schedule(action, by)
	switch {
	case err != nil:
		writeJSON(w, 500, map[string]string{"error": err.Error()})
	case !ok:
		writeJSON(w, 409, map[string]string{"error": "ya hay una accion en curso"})
	default:
		writeJSON(w, 202, map[string]string{"status": "ok", "action": action})
	}
}

// ------------------------------------------------------------------ cliente entre nodos

// callPeer envia una peticion firmada a otro agente Go.
func (s *Server) callPeer(n store.Node, method, path string, body []byte, limit int64) (int, []byte, error) {
	ip := net.ParseIP(n.IP)
	if ip == nil || !netutil.InLAN(ip) {
		return 0, nil, errors.New("el nodo no esta en la LAN")
	}
	ts := s.Now().Unix()
	nonce := proto.NewNonce()
	url := fmt.Sprintf("http://%s%s", net.JoinHostPort(ip.String(), strconv.Itoa(n.Port)), path)
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set(proto.HeaderTime, strconv.FormatInt(ts, 10))
	req.Header.Set(proto.HeaderNonce, nonce)
	req.Header.Set(proto.HeaderTo, n.ID)
	req.Header.Set(proto.HeaderSignature, proto.HTTPSignature(s.Keys.API, method, path, n.ID, ts, nonce, body))
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	return s.do(req, limit)
}

// callLegacyShutdown usa el contrato del agente Python (X-Token en claro por la LAN).
func (s *Server) callLegacyShutdown(n store.Node) (int, []byte, error) {
	ip := net.ParseIP(n.IP)
	if ip == nil || !netutil.InLAN(ip) {
		return 0, nil, errors.New("el nodo no esta en la LAN")
	}
	url := fmt.Sprintf("http://%s/shutdown", net.JoinHostPort(ip.String(), strconv.Itoa(n.Port)))
	req, err := http.NewRequest("POST", url, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Token", string(s.Token))
	return s.do(req, maxBody)
}

func (s *Server) do(req *http.Request, limit int64) (int, []byte, error) {
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return 0, nil, err
	}
	if int64(len(b)) > limit {
		return 0, nil, errors.New("respuesta demasiado grande")
	}
	return resp.StatusCode, b, nil
}

// ListenAndServe arranca ambas APIs; devuelve el primer error fatal.
func (s *Server) ListenAndServe(lanAddr string, localAddrs []string) error {
	s.init()
	errc := make(chan error, 1+len(localAddrs))
	lanLn, err := net.Listen("tcp", lanAddr)
	if err != nil {
		return fmt.Errorf("API LAN %s: %w", lanAddr, err)
	}
	go func() { errc <- newHTTPServer(s.LANHandler()).Serve(lanLn) }()
	s.Log.Info("API LAN (firmada) escuchando", "addr", lanAddr)

	local := s.LocalHandler()
	started := 0
	for _, a := range localAddrs {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			s.Log.Warn("no se pudo abrir la API local", "addr", a, "err", err)
			continue
		}
		started++
		go func() { errc <- newHTTPServer(local).Serve(ln) }()
		s.Log.Info("dashboard y API local", "url", "http://"+a+"/")
	}
	if started == 0 {
		return errors.New("no se pudo abrir ninguna direccion local")
	}
	return <-errc
}
