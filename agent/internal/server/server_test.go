package server

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"power-control/agent/internal/discovery"
	"power-control/agent/internal/metrics"
	"power-control/agent/internal/netutil"
	"power-control/agent/internal/power"
	"power-control/agent/internal/proto"
	"power-control/agent/internal/store"
)

const token = "token-de-prueba-0123456789abcdef"

func init() {
	// 127.0.0.0/8 y 192.0.2.0/24 (TEST-NET-1, el RemoteAddr de httptest) hacen de LAN.
	for _, c := range []string{"127.0.0.0/8", "192.0.2.0/24"} {
		_, n, _ := net.ParseCIDR(c)
		netutil.ExtraLANs = append(netutil.ExtraLANs, netutil.LAN{Iface: "test", IP: n.IP, Net: n})
	}
	netutil.Invalidate()
}

type recorder struct {
	mu   sync.Mutex
	acts []string
}

func (r *recorder) run(a string) error {
	r.mu.Lock()
	r.acts = append(r.acts, a)
	r.mu.Unlock()
	return nil
}

func (r *recorder) wait(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		if len(r.acts) >= n {
			out := append([]string(nil), r.acts...)
			r.mu.Unlock()
			return out
		}
		r.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.Fatalf("se esperaban %d acciones, hay %v", n, r.acts)
	return nil
}

var sharedMetrics = metrics.New(50*time.Millisecond, 5)

func init() { sharedMetrics.Start() }

func newServer(id string, actions ...string) (*Server, *recorder) {
	rec := &recorder{}
	st, _ := store.Open("")
	self := discovery.Self{ID: id, HTTPPort: 8765, Actions: actions, OS: "linux"}
	s := &Server{Self: self, Token: []byte(token), Keys: proto.DeriveKeys([]byte(token)), Store: st,
		Disc: &discovery.Discovery{Interval: 30 * time.Second, Store: st}, Metrics: sharedMetrics,
		Power: &power.Executor{Run: rec.run}, LocalPort: 8770, NoAuth: true}
	return s, rec
}

func signedReq(s *Server, method, path, to string, body string, ts int64, nonce string) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set(proto.HeaderTime, strconv.FormatInt(ts, 10))
	r.Header.Set(proto.HeaderNonce, nonce)
	r.Header.Set(proto.HeaderTo, to)
	r.Header.Set(proto.HeaderSignature, proto.HTTPSignature(s.Keys.API, method, path, to, ts, nonce, []byte(body)))
	return r
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// ------------------------------------------------------------------ API LAN

func TestLANHealthAndLegacyShutdown(t *testing.T) {
	s, rec := newServer("nas", "shutdown")
	h := s.LANHandler()
	if w := serve(h, httptest.NewRequest("GET", "/health", nil)); w.Code != 200 || w.Body.String() != "ok\n" {
		t.Fatalf("/health: %d %q", w.Code, w.Body.String())
	}
	r := httptest.NewRequest("POST", "/shutdown", nil)
	r.Header.Set("X-Token", "malo")
	if w := serve(h, r); w.Code != 403 {
		t.Fatalf("token malo: %d", w.Code)
	}
	r = httptest.NewRequest("POST", "/shutdown", nil)
	r.Header.Set("X-Token", token)
	if w := serve(h, r); w.Code != 200 || w.Body.String() != "shutting down\n" {
		t.Fatalf("token bueno: %d %q", w.Code, w.Body.String())
	}
	if acts := rec.wait(t, 1); acts[0] != "shutdown" {
		t.Fatalf("accion: %v", acts)
	}
}

func TestLegacyShutdownRespectsActions(t *testing.T) {
	s, _ := newServer("laptop", "suspend")
	r := httptest.NewRequest("POST", "/shutdown", nil)
	r.Header.Set("X-Token", token)
	if w := serve(s.LANHandler(), r); w.Code != 403 {
		t.Fatalf("shutdown no permitido: %d", w.Code)
	}
}

func TestLANRejectsNonLAN(t *testing.T) {
	s, _ := newServer("nas", "shutdown")
	for _, addr := range []string{"100.74.121.67:5000", "8.8.8.8:5000"} { // Tailscale, internet
		r := httptest.NewRequest("GET", "/health", nil)
		r.RemoteAddr = addr
		if w := serve(s.LANHandler(), r); w.Code != 403 {
			t.Errorf("%s: %d", addr, w.Code)
		}
	}
}

func TestSignedPower(t *testing.T) {
	s, rec := newServer("nas", "shutdown", "suspend")
	h := s.LANHandler()
	now := time.Now().Unix()
	body := `{"action":"suspend"}`

	n1 := proto.NewNonce()
	if w := serve(h, signedReq(s, "POST", "/v1/power", "nas", body, now, n1)); w.Code != 202 {
		t.Fatalf("firmada valida: %d %s", w.Code, w.Body.String())
	}
	if acts := rec.wait(t, 1); acts[0] != "suspend" {
		t.Fatalf("accion: %v", acts)
	}
	if w := serve(h, signedReq(s, "POST", "/v1/power", "nas", body, now, n1)); w.Code != 401 {
		t.Fatalf("replay aceptado: %d", w.Code)
	}
	if w := serve(h, signedReq(s, "POST", "/v1/power", "opi", body, now, proto.NewNonce())); w.Code != 401 {
		t.Fatalf("destino ajeno aceptado: %d", w.Code)
	}
	if w := serve(h, signedReq(s, "POST", "/v1/power", "nas", body, now-600, proto.NewNonce())); w.Code != 401 {
		t.Fatalf("hora vieja aceptada: %d", w.Code)
	}
	r := signedReq(s, "POST", "/v1/power", "nas", body, now, proto.NewNonce())
	r.Body = io.NopCloser(strings.NewReader(`{"action":"shutdown"}`)) // cuerpo cambiado tras firmar
	if w := serve(h, r); w.Code != 401 {
		t.Fatalf("cuerpo alterado aceptado: %d", w.Code)
	}
	other := proto.DeriveKeys([]byte("otro-token-0123456789abcdef"))
	r = signedReq(&Server{Keys: other}, "POST", "/v1/power", "nas", body, now, proto.NewNonce())
	if w := serve(h, r); w.Code != 401 {
		t.Fatalf("otro token aceptado: %d", w.Code)
	}
	if w := serve(h, signedReq(s, "POST", "/v1/power", "nas", `{"action":"reboot"}`, now, proto.NewNonce())); w.Code != 400 {
		t.Fatalf("accion desconocida: %d", w.Code)
	}
}

func TestSignedPowerRespectsActions(t *testing.T) {
	s, _ := newServer("nas", "shutdown")
	w := serve(s.LANHandler(), signedReq(s, "POST", "/v1/power", "nas", `{"action":"suspend"}`,
		time.Now().Unix(), proto.NewNonce()))
	if w.Code != 403 {
		t.Fatalf("suspend no permitido: %d", w.Code)
	}
}

func TestLANDoesNotServeDashboard(t *testing.T) {
	s, _ := newServer("nas", "shutdown")
	for _, p := range []string{"/", "/api/nodes", "/api/stats", "/app.js"} {
		if w := serve(s.LANHandler(), httptest.NewRequest("GET", p, nil)); w.Code != 404 {
			t.Errorf("%s expuesto en la LAN: %d", p, w.Code)
		}
	}
}

// ------------------------------------------------------------------ API local

func localReq(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, "http://127.0.0.1:8770"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:50000"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	return r
}

func TestLocalGuard(t *testing.T) {
	s, rec := newServer("laptop", "shutdown", "suspend")
	h := s.LocalHandler()
	ok := localReq("GET", "/api/nodes", "")
	if w := serve(h, ok); w.Code != 200 {
		t.Fatalf("peticion local valida: %d", w.Code)
	}
	cases := []struct {
		name string
		mod  func(*http.Request)
		code int
	}{
		{"IP LAN", func(r *http.Request) { r.RemoteAddr = "192.0.2.10:5000" }, 403},
		{"DNS rebinding", func(r *http.Request) { r.Host = "evil.example:8770" }, 421},
		{"otro puerto", func(r *http.Request) { r.Host = "127.0.0.1:9999" }, 421},
		{"Origin ajeno", func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }, 403},
		{"Origin null", func(r *http.Request) { r.Header.Set("Origin", "null") }, 403},
		{"Origin localhost otro puerto", func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:3000") }, 403},
		{"cross-site", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, 403},
		{"same-site", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }, 403},
	}
	for _, c := range cases {
		r := localReq("POST", "/api/nodes/laptop/power", `{"action":"suspend"}`)
		c.mod(r)
		if w := serve(h, r); w.Code != c.code {
			t.Errorf("%s: %d (esperado %d)", c.name, w.Code, c.code)
		}
	}
	// Un formulario HTML no puede mandar application/json sin preflight.
	r := localReq("POST", "/api/nodes/laptop/power", "")
	r.Body = io.NopCloser(strings.NewReader(`{"action":"suspend"}`))
	r.Header.Set("Content-Type", "text/plain")
	if w := serve(h, r); w.Code != 415 {
		t.Errorf("text/plain: %d", w.Code)
	}
	// Ninguna respuesta habilita CORS.
	r = localReq("OPTIONS", "/api/nodes", "")
	r.Header.Set("Origin", "http://evil.example")
	if w := serve(h, r); w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("responde cabeceras CORS")
	}
	// Ninguna de las peticiones rechazadas llego a ejecutar nada.
	time.Sleep(50 * time.Millisecond)
	rec.mu.Lock()
	n := len(rec.acts)
	rec.mu.Unlock()
	if n != 0 {
		t.Fatalf("se ejecutaron acciones rechazadas: %d", n)
	}
	// Same-origin real (como lo hace el dashboard).
	r = localReq("POST", "/api/nodes/laptop/power", `{"action":"suspend"}`)
	r.Header.Set("Origin", "http://127.0.0.1:8770")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if w := serve(h, r); w.Code != 202 {
		t.Fatalf("same-origin: %d %s", w.Code, w.Body.String())
	}
	rec.wait(t, 1)
	for _, host := range []string{"localhost:8770", "[::1]:8770"} {
		r = localReq("GET", "/", "")
		r.Host = host
		if w := serve(h, r); w.Code != 200 || w.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("Host %s: %d", host, w.Code)
		}
	}
}

func TestLocalDashboardFiles(t *testing.T) {
	s, _ := newServer("laptop", "shutdown")
	h := s.LocalHandler()
	for p, ct := range map[string]string{"/": "text/html", "/app.js": "javascript", "/app.css": "text/css"} {
		w := serve(h, localReq("GET", p, ""))
		if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), ct) {
			t.Errorf("%s: %d %s", p, w.Code, w.Header().Get("Content-Type"))
		}
	}
	if w := serve(h, localReq("GET", "/../go.mod", "")); w.Code == 200 {
		t.Error("path traversal")
	}
}

func TestLocalWakeValidation(t *testing.T) {
	s, _ := newServer("laptop", "shutdown")
	h := s.LocalHandler()
	for _, body := range []string{`{"mac":"zz"}`, `{"mac":"ff:ff:ff:ff:ff:ff"}`, `nope`} {
		if w := serve(h, localReq("POST", "/api/wake", body)); w.Code != 400 {
			t.Errorf("%s: %d", body, w.Code)
		}
	}
	s.Store.Upsert(store.Node{ID: "nomac", Role: "agent", IP: "127.0.0.1", Port: 1})
	if w := serve(h, localReq("POST", "/api/nodes/nomac/wake", "{}")); w.Code != 409 {
		t.Errorf("sin MAC: %d", w.Code)
	}
	if w := serve(h, localReq("POST", "/api/nodes/nadie/wake", "{}")); w.Code != 404 {
		t.Errorf("desconocido: %d", w.Code)
	}
	if w := serve(h, localReq("POST", "/api/nodes/laptop/wake", "{}")); w.Code != 400 {
		t.Errorf("a si mismo: %d", w.Code)
	}
	if w := serve(h, localReq("GET", "/api/wol", "")); w.Code != 501 {
		t.Errorf("/api/wol sin monitor: %d", w.Code)
	}
}

// ------------------------------------------------------------------ nodo a nodo

// startPeer levanta la API LAN de un nodo en 127.0.0.1 y lo registra en `from`.
func startPeer(t *testing.T, from *Server, id string, signed bool, actions ...string) (*Server, *recorder) {
	t.Helper()
	peer, rec := newServer(id, actions...)
	ts := httptest.NewServer(peer.LANHandler())
	t.Cleanup(ts.Close)
	_, portStr, _ := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
	port, _ := strconv.Atoi(portStr)
	from.Store.Upsert(store.Node{ID: id, Role: "agent", IP: "127.0.0.1", Port: port, Signed: signed,
		Actions: actions, MAC: "02:00:00:00:00:01", LastSeen: time.Now()})
	return peer, rec
}

func TestPowerRemoteNode(t *testing.T) {
	me, _ := newServer("laptop", "shutdown", "suspend")
	_, macRec := startPeer(t, me, "mac-mini", true, "suspend")
	h := me.LocalHandler()

	if w := serve(h, localReq("POST", "/api/nodes/mac-mini/power", `{"action":"suspend"}`)); w.Code != 202 {
		t.Fatalf("suspender remoto: %d %s", w.Code, w.Body.String())
	}
	if acts := macRec.wait(t, 1); acts[0] != "suspend" {
		t.Fatalf("el nodo remoto ejecuto %v", acts)
	}
	if w := serve(h, localReq("POST", "/api/nodes/mac-mini/power", `{"action":"shutdown"}`)); w.Code != 403 {
		t.Fatalf("accion no anunciada: %d", w.Code)
	}
}

func TestPowerRemoteRejectsWhenPeerDisagrees(t *testing.T) {
	me, _ := newServer("laptop", "shutdown")
	// El nodo anuncia "suspend" pero su configuracion real no lo permite.
	peer, rec := startPeer(t, me, "nas", true, "suspend")
	peer.Self.Actions = []string{"shutdown"}
	w := serve(me.LocalHandler(), localReq("POST", "/api/nodes/nas/power", `{"action":"suspend"}`))
	if w.Code != 502 {
		t.Fatalf("esperaba 502, %d %s", w.Code, w.Body.String())
	}
	time.Sleep(50 * time.Millisecond)
	if len(rec.acts) != 0 {
		t.Fatal("el nodo ejecuto una accion no permitida")
	}
}

func TestPowerLegacyPythonPeer(t *testing.T) {
	me, _ := newServer("laptop", "shutdown")
	_, rec := startPeer(t, me, "opi", false, "shutdown")
	if w := serve(me.LocalHandler(), localReq("POST", "/api/nodes/opi/power", `{"action":"shutdown"}`)); w.Code != 202 {
		t.Fatalf("legacy: %d %s", w.Code, w.Body.String())
	}
	rec.wait(t, 1)
}

func TestRemoteStats(t *testing.T) {
	me, _ := newServer("laptop", "shutdown")
	startPeer(t, me, "nas", true, "shutdown")
	h := me.LocalHandler()
	var w *httptest.ResponseRecorder
	for i := 0; i < 60; i++ {
		if w = serve(h, localReq("GET", "/api/stats?node=nas", "")); w.Code == 200 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	var snap map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &snap) != nil || snap["cpu"] == nil {
		t.Fatalf("stats remotas: %d %s", w.Code, w.Body.String())
	}
	if w := serve(h, localReq("GET", "/api/stats?node=bad%20id", "")); w.Code != 400 {
		t.Fatalf("id invalido: %d", w.Code)
	}
}

func TestNodesListAndForget(t *testing.T) {
	me, _ := newServer("laptop", "shutdown")
	startPeer(t, me, "nas", true, "shutdown")
	h := me.LocalHandler()
	var resp struct {
		Self  selfView   `json:"self"`
		Nodes []nodeView `json:"nodes"`
	}
	w := serve(h, localReq("GET", "/api/nodes", ""))
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Self.ID != "laptop" || len(resp.Nodes) != 1 || !resp.Nodes[0].Online || !resp.Nodes[0].CanWake {
		t.Fatalf("lista: %+v", resp)
	}
	// Un nodo que anuncia que no soporta WoL no se ofrece para encender.
	n, _ := me.Store.Get("nas")
	n.WoL = "unsupported"
	me.Store.Upsert(n)
	resp.Nodes = nil
	json.Unmarshal(serve(h, localReq("GET", "/api/nodes", "")).Body.Bytes(), &resp)
	if resp.Nodes[0].CanWake || resp.Nodes[0].WoL != "unsupported" {
		t.Fatalf("sin soporte de WoL: %+v", resp.Nodes[0])
	}
	if w := serve(h, localReq("DELETE", "/api/nodes/nas", "{}")); w.Code != 200 {
		t.Fatalf("olvidar: %d", w.Code)
	}
	if _, ok := me.Store.Get("nas"); ok {
		t.Fatal("no se olvido")
	}
}
