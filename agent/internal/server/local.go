package server

import (
	"embed"
	"encoding/json"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"power-control/agent/internal/netutil"
	"power-control/agent/internal/power"
	"power-control/agent/internal/proto"
	"power-control/agent/internal/store"
	"power-control/agent/internal/wol"
	"power-control/agent/internal/wolcfg"
)

//go:embed web
var webFS embed.FS

// allowedHosts son los valores de Host aceptados en la API local. Comprobarlo
// bloquea el DNS rebinding (una web que apunta su dominio a 127.0.0.1).
func (s *Server) allowedHosts() map[string]bool {
	p := strconv.Itoa(s.LocalPort)
	return map[string]bool{"127.0.0.1:" + p: true, "localhost:" + p: true, "[::1]:" + p: true}
}

// localGuard aplica las reglas de la API local:
//   - la conexion debe venir de loopback;
//   - Host debe ser 127.0.0.1/localhost/[::1] con nuestro puerto;
//   - si hay Origin, debe ser exactamente el nuestro (same-origin);
//   - Sec-Fetch-Site, si existe, debe ser same-origin o none;
//   - las peticiones que modifican exigen Content-Type: application/json, que un
//     formulario HTML no puede enviar sin preflight CORS (y nunca respondemos CORS).
func (s *Server) localGuard(next http.Handler) http.Handler {
	hosts := s.allowedHosts()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := remoteIP(r)
		if ip == nil || !ip.IsLoopback() {
			writeText(w, 403, "forbidden")
			return
		}
		if !hosts[strings.ToLower(r.Host)] {
			writeText(w, 421, "host no permitido")
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			writeText(w, 403, "origen no permitido")
			return
		}
		if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
			writeText(w, 403, "peticion cruzada no permitida")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if mt != "application/json" {
				writeText(w, 415, "se requiere Content-Type: application/json")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// LocalHandler devuelve el handler de la API local (dashboard incluido).
func (s *Server) LocalHandler() http.Handler {
	s.init()
	if s.Sessions == nil && !s.NoAuth {
		panic("server: Sessions es obligatorio salvo con NoAuth")
	}
	static, _ := fs.Sub(webFS, "web")
	files := http.FileServer(http.FS(static))
	serveFile := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			writeHeaders(w)
			r2 := r.Clone(r.Context())
			r2.URL.Path = name
			files.ServeHTTP(w, r2)
		}
	}

	// Con sesion.
	api := http.NewServeMux()
	api.HandleFunc("GET /api/nodes", s.apiNodes)
	api.HandleFunc("GET /api/stats", s.apiStats)
	api.HandleFunc("POST /api/discover", func(w http.ResponseWriter, r *http.Request) {
		s.Disc.QueryNow(30 * time.Second)
		writeJSON(w, 202, map[string]string{"status": "ok"})
	})
	api.HandleFunc("POST /api/nodes/{id}/wake", s.apiWake)
	api.HandleFunc("POST /api/nodes/{id}/power", s.apiPower)
	api.HandleFunc("DELETE /api/nodes/{id}", s.apiForget)
	api.HandleFunc("POST /api/wake", s.apiWakeMAC)
	api.HandleFunc("GET /api/wol", s.apiWoL)
	api.HandleFunc("POST /api/wol/enable", s.apiWoLEnable)
	api.HandleFunc("GET /{$}", serveFile("/"))
	api.HandleFunc("GET /app.js", serveFile("/app.js"))
	api.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { writeText(w, 404, "not found") })

	// Sin sesion: lo necesario para iniciarla.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", serveFile("/login.html"))
	mux.HandleFunc("GET /login.js", serveFile("/login.js"))
	mux.HandleFunc("GET /app.css", serveFile("/app.css"))
	mux.HandleFunc("GET /api/auth", s.apiAuthStatus)
	mux.HandleFunc("POST /api/login", s.apiLogin)
	mux.HandleFunc("POST /api/logout", s.apiLogout)
	mux.Handle("/", s.requireSession(api))
	return s.localGuard(mux)
}

type selfView struct {
	ID      string   `json:"id"`
	Role    string   `json:"role"`
	Self    bool     `json:"self"`
	Online  bool     `json:"online"`
	Model   string   `json:"model,omitempty"`
	OS      string   `json:"os,omitempty"`
	Actions []string `json:"actions"`
	Port    int      `json:"port"`
	MACs    []string `json:"macs"`
	IPs     []string `json:"ips"`
	WoL     string   `json:"wol"`
}

type nodeView struct {
	store.Node
	Pending  string  `json:"pending,omitempty"`   // waking | shutting_down | suspending
	PendingS float64 `json:"pending_s,omitempty"` // segundos desde que empezo
	Result   string  `json:"result,omitempty"`    // resultado de la ultima accion (5 min)
	ResultOK bool    `json:"result_ok,omitempty"`
	Online   bool    `json:"online"`
	AgeS     float64 `json:"age_s"`
	CanWake  bool    `json:"can_wake"`
	CanStats bool    `json:"can_stats"`
}

func (s *Server) selfView() selfView {
	v := selfView{ID: s.Self.ID, Role: "agent", Self: true, Online: true, Model: s.Self.Model, OS: s.Self.OS,
		Actions: s.Self.Actions, Port: s.Self.HTTPPort, MACs: []string{}, IPs: []string{}, WoL: s.WoL.State()}
	seen := map[string]bool{}
	for _, l := range netutil.LANs() {
		v.IPs = append(v.IPs, l.IP.String())
		if m := l.MAC.String(); m != "" && !seen[m] {
			seen[m] = true
			v.MACs = append(v.MACs, m)
		}
	}
	return v
}

func (s *Server) apiNodes(w http.ResponseWriter, r *http.Request) {
	nodes := []nodeView{}
	for _, n := range s.Store.List() {
		v := nodeView{Node: n, Online: s.online(n),
			AgeS:    float64(int64(time.Since(n.LastSeen).Seconds()*10)) / 10,
			CanWake: n.MAC != "" && n.Role == "agent" && n.WoL != wolcfg.Unsupported, CanStats: n.Signed}
		if t, ok := s.transitionOf(n.ID); ok {
			v.Pending, v.PendingS = t.kind, float64(int64(time.Since(t.since).Seconds()))
		}
		if r, ok := s.lastResult(n.ID); ok {
			v.Result, v.ResultOK = r.msg, r.ok
		}
		nodes = append(nodes, v)
	}
	writeJSON(w, 200, map[string]any{"self": s.selfView(), "nodes": nodes})
}

func (s *Server) apiStats(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("node")
	if id == "" || id == s.Self.ID {
		b, ok := s.statsJSON()
		if !ok {
			writeJSON(w, 503, map[string]string{"error": "aun no hay muestras"})
			return
		}
		writeRawJSON(w, 200, b)
		return
	}
	n, ok := s.lookup(w, id)
	if !ok {
		return
	}
	if !n.Signed {
		writeJSON(w, 501, map[string]string{"error": "ese nodo no expone metricas a otros agentes"})
		return
	}
	code, body, err := s.callPeer(n, "GET", "/v1/stats", nil, maxStatsBody)
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": err.Error()})
		return
	}
	if code != 200 || !json.Valid(body) {
		writeJSON(w, 502, map[string]string{"error": "el nodo respondio " + strconv.Itoa(code)})
		return
	}
	writeRawJSON(w, 200, body)
}

func (s *Server) lookup(w http.ResponseWriter, id string) (store.Node, bool) {
	if !proto.IDRE.MatchString(id) {
		writeJSON(w, 400, map[string]string{"error": "id invalido"})
		return store.Node{}, false
	}
	n, ok := s.Store.Get(id)
	if !ok {
		writeJSON(w, 404, map[string]string{"error": "nodo desconocido"})
		return store.Node{}, false
	}
	return n, true
}

func (s *Server) sendWake(w http.ResponseWriter, mac string) bool {
	hw, err := wol.ParseMAC(mac)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return false
	}
	if err := wol.Send(hw, netutil.Broadcasts()); err != nil {
		writeJSON(w, 502, map[string]string{"error": err.Error()})
		return false
	}
	s.Log.Info("paquete magico enviado", "mac", hw.String())
	s.Disc.QueryNow(2 * time.Minute)
	writeJSON(w, 202, map[string]string{"status": "ok", "mac": hw.String()})
	return true
}

func (s *Server) apiWake(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == s.Self.ID {
		writeJSON(w, 400, map[string]string{"error": "este equipo ya esta encendido"})
		return
	}
	n, ok := s.lookup(w, id)
	if !ok {
		return
	}
	if n.MAC == "" {
		writeJSON(w, 409, map[string]string{"error": "no se conoce la MAC de este nodo"})
		return
	}
	if s.sendWake(w, n.MAC) {
		s.startTransition(n, TransWake)
	}
}

// apiWakeMAC envia WoL a una MAC arbitraria: {"mac":"aa:bb:..."}.
func (s *Server) apiWakeMAC(w http.ResponseWriter, r *http.Request) {
	var req struct {
		MAC string `json:"mac"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil || json.Unmarshal(body, &req) != nil {
		writeJSON(w, 400, map[string]string{"error": "JSON invalido"})
		return
	}
	s.sendWake(w, req.MAC)
}

func (s *Server) apiPower(w http.ResponseWriter, r *http.Request) {
	var req powerReq
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil || json.Unmarshal(body, &req) != nil || !power.Valid(req.Action) {
		writeJSON(w, 400, map[string]string{"error": `se espera {"action":"shutdown"|"suspend"}`})
		return
	}
	id := r.PathValue("id")
	if id == s.Self.ID {
		s.runLocal(w, req.Action, "api local")
		return
	}
	n, ok := s.lookup(w, id)
	if !ok {
		return
	}
	if n.Role != "agent" {
		writeJSON(w, 400, map[string]string{"error": "ese nodo no es un agente"})
		return
	}
	if !contains(n.Actions, req.Action) {
		writeJSON(w, 403, map[string]string{"error": "el nodo no permite: " + req.Action})
		return
	}
	var code int
	var resp []byte
	if n.Signed {
		payload, _ := json.Marshal(powerReq{Action: req.Action})
		code, resp, err = s.callPeer(n, "POST", "/v1/power", payload, maxBody)
	} else {
		code, resp, err = s.callLegacyShutdown(n) // agente Python
	}
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": err.Error()})
		return
	}
	s.Disc.QueryNow(2 * time.Minute)
	if code >= 200 && code < 300 {
		kind := TransShutdown
		if req.Action == power.Suspend {
			kind = TransSuspend
		}
		s.startTransition(n, kind)
		writeJSON(w, 202, map[string]string{"status": "ok", "action": req.Action, "node": n.ID})
		return
	}
	writeJSON(w, 502, map[string]string{"error": "el nodo respondio " + strconv.Itoa(code) + ": " +
		proto.CleanText(string(resp), 200)})
}

func (s *Server) apiForget(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !proto.IDRE.MatchString(id) {
		writeJSON(w, 400, map[string]string{"error": "id invalido"})
		return
	}
	if !s.Store.Delete(id) {
		writeJSON(w, 404, map[string]string{"error": "nodo desconocido"})
		return
	}
	_ = s.Store.Flush()
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// LocalAddrs son las direcciones de loopback donde escucha la API local.
func LocalAddrs(port int) []string {
	p := strconv.Itoa(port)
	return []string{net.JoinHostPort("127.0.0.1", p), net.JoinHostPort("::1", p)}
}

// apiWoL devuelve el detalle de Wake-on-LAN de este equipo (?refresh=1 vuelve a comprobar).
func (s *Server) apiWoL(w http.ResponseWriter, r *http.Request) {
	if s.WoL == nil {
		writeJSON(w, 501, map[string]string{"error": "deteccion de Wake-on-LAN desactivada"})
		return
	}
	st := s.WoL.Status()
	if r.URL.Query().Get("refresh") == "1" || st.State == "" {
		st = s.WoL.Refresh()
	}
	writeJSON(w, 200, st)
}

// apiWoLEnable activa WoL en este equipo (el agente corre como root/SYSTEM).
func (s *Server) apiWoLEnable(w http.ResponseWriter, r *http.Request) {
	if s.WoL == nil {
		writeJSON(w, 501, map[string]string{"error": "deteccion de Wake-on-LAN desactivada"})
		return
	}
	_, done, err := wolcfg.Enable()
	st := s.WoL.Refresh()
	if done == nil {
		done = []string{}
	}
	resp := map[string]any{"status": st, "done": done}
	if err != nil {
		resp["error"] = err.Error()
		writeJSON(w, 500, resp)
		return
	}
	if st.State == wolcfg.On {
		s.WoL.SetKeep(true) // reactivarlo si el driver lo olvida
		if s.OnWoLEnabled != nil {
			s.OnWoLEnabled()
		}
	}
	s.Log.Info("Wake-on-LAN activado desde el dashboard", "state", st.State, "cambios", done)
	writeJSON(w, 200, resp)
}
