// Package discovery implementa el descubrimiento UDP firmado (PA1), compatible
// con el componente power_discovery del ESP32 y con el agente Python original.
package discovery

import (
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"

	"power-control/agent/internal/netutil"
	"power-control/agent/internal/proto"
	"power-control/agent/internal/store"
	"power-control/agent/internal/wolcfg"
)

const (
	pendingTTL  = 10 * time.Second  // esperamos respuestas a una consulta propia
	seenTTL     = 120 * time.Second // anti-replay de consultas ajenas
	rateWindow  = 10 * time.Second
	rateMax     = 10 // respuestas maximas por IP de origen y ventana
	maxSeen     = 1024
	burstPeriod = 5 * time.Second
)

// Self describe a este nodo tal como se anuncia.
type Self struct {
	ID       string
	HTTPPort int
	Model    string
	OS       string
	Actions  []string
	WoL      func() string // estado de Wake-on-LAN de este equipo (wolcfg)
}

type Discovery struct {
	Key           []byte
	Self          Self
	Port          int           // puerto UDP local
	BroadcastPort int           // puerto destino de las consultas (= Port salvo pruebas)
	Interval      time.Duration // entre consultas
	Targets       func() []string
	Store         *store.Store
	Log           *slog.Logger

	conn    *net.UDPConn
	mu      sync.Mutex
	pending map[string]time.Time
	seen    map[string]time.Time
	rate    map[string]*window
	burst   time.Time // hasta cuando consultar cada burstPeriod
	wake    chan struct{}
}

type window struct {
	start time.Time
	count int
}

func (d *Discovery) Start() error {
	if d.BroadcastPort == 0 {
		d.BroadcastPort = d.Port
	}
	if d.Targets == nil {
		d.Targets = netutil.Broadcasts
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: d.Port})
	if err != nil {
		return err
	}
	d.conn = conn
	d.pending = map[string]time.Time{}
	d.seen = map[string]time.Time{}
	d.rate = map[string]*window{}
	d.wake = make(chan struct{}, 1)
	go d.recvLoop()
	go d.queryLoop()
	d.Log.Info("descubrimiento UDP", "port", d.Port, "id", d.Self.ID, "interval", d.Interval)
	return nil
}

// Online dice si un nodo respondio hace poco.
func (d *Discovery) Online(n store.Node) bool {
	return time.Since(n.LastSeen) < d.Interval*5/2
}

// QueryNow consulta ya y luego cada 5 s durante `burst` (util tras encender/apagar).
func (d *Discovery) QueryNow(burst time.Duration) {
	d.mu.Lock()
	if until := time.Now().Add(burst); until.After(d.burst) {
		d.burst = until
	}
	d.mu.Unlock()
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

func (d *Discovery) queryLoop() {
	for {
		d.sendQuery()
		d.expire()
		if err := d.Store.Flush(); err != nil {
			d.Log.Warn("no se pudo guardar la lista de nodos", "err", err)
		}
		next := d.Interval
		d.mu.Lock()
		if time.Now().Before(d.burst) {
			next = burstPeriod
		}
		d.mu.Unlock()
		select {
		case <-time.After(next):
		case <-d.wake:
		}
	}
}

func (d *Discovery) sendQuery() {
	nonce := proto.NewNonce()
	d.mu.Lock()
	d.pending[nonce] = time.Now()
	d.mu.Unlock()
	pkt, err := proto.Pack(d.Key, map[string]any{"t": "q", "n": nonce, "from": d.Self.ID})
	if err != nil {
		return
	}
	for _, addr := range d.Targets() {
		ip := net.ParseIP(addr)
		if ip == nil {
			continue
		}
		if _, err := d.conn.WriteToUDP(pkt, &net.UDPAddr{IP: ip, Port: d.BroadcastPort}); err != nil {
			d.Log.Debug("no se pudo enviar la consulta", "to", addr, "err", err)
		}
	}
}

func (d *Discovery) expire() {
	now := time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	for n, t := range d.pending {
		if now.Sub(t) >= pendingTTL {
			delete(d.pending, n)
		}
	}
	for n, t := range d.seen {
		if now.Sub(t) >= seenTTL {
			delete(d.seen, n)
		}
	}
	for ip, w := range d.rate {
		if now.Sub(w.start) >= rateWindow {
			delete(d.rate, ip)
		}
	}
}

func (d *Discovery) recvLoop() {
	buf := make([]byte, proto.MaxPacket+1)
	for {
		n, src, err := d.conn.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			d.Log.Debug("recv", "err", err)
			time.Sleep(100 * time.Millisecond)
			continue
		}
		d.handle(buf[:n], src)
	}
}

func (d *Discovery) handle(data []byte, src *net.UDPAddr) {
	if !netutil.InLAN(src.IP) {
		return // solo LAN: ni VPN ni internet
	}
	msg := proto.Unpack(d.Key, data)
	if msg == nil {
		d.Log.Debug("paquete descartado (sin firma valida)", "from", src.IP.String())
		return
	}
	nonce, _ := msg["n"].(string)
	if !proto.NonceRE.MatchString(nonce) {
		return
	}
	switch msg["t"] {
	case "q":
		d.onQuery(msg, nonce, src)
	case "r":
		d.onResponse(msg, nonce, src)
	}
}

func (d *Discovery) rateOK(ip string, now time.Time) bool {
	w := d.rate[ip]
	if w == nil || now.Sub(w.start) >= rateWindow {
		d.rate[ip] = &window{start: now, count: 1}
		return true
	}
	w.count++
	return w.count <= rateMax
}

func (d *Discovery) onQuery(msg map[string]any, nonce string, src *net.UDPAddr) {
	if from, _ := msg["from"].(string); from == d.Self.ID {
		return // nuestro propio broadcast
	}
	now := time.Now()
	d.mu.Lock()
	if _, dup := d.seen[nonce]; dup || len(d.seen) > maxSeen {
		d.mu.Unlock()
		return // replay o inundacion
	}
	d.seen[nonce] = now
	ok := d.rateOK(src.IP.String(), now)
	d.mu.Unlock()
	if !ok {
		return
	}
	local := netutil.LocalIPFor(src.IP)
	if local == nil {
		return
	}
	reply := map[string]any{
		"t": "r", "n": nonce, "role": "agent", "id": d.Self.ID, "ip": local.String(),
		"port": d.Self.HTTPPort, "model": d.Self.Model,
		// Extensiones (el ESP32 y el agente Python las ignoran):
		"v": 2, "os": d.Self.OS, "actions": d.Self.Actions,
	}
	if d.Self.WoL != nil {
		reply["wol"] = d.Self.WoL()
	}
	if hw := netutil.MACFor(local); len(hw) == 6 {
		reply["mac"] = hw.String()
	}
	pkt, err := proto.Pack(d.Key, reply)
	if err != nil || len(pkt) > proto.MaxPacket {
		return
	}
	_, _ = d.conn.WriteToUDP(pkt, src)
}

func (d *Discovery) onResponse(msg map[string]any, nonce string, src *net.UDPAddr) {
	now := time.Now()
	d.mu.Lock()
	sent, ours := d.pending[nonce]
	d.mu.Unlock()
	if !ours || now.Sub(sent) >= pendingTTL {
		return // no es respuesta a una consulta nuestra reciente
	}
	id, _ := msg["id"].(string)
	role, _ := msg["role"].(string)
	ipStr, _ := msg["ip"].(string)
	if !proto.IDRE.MatchString(id) || id == d.Self.ID || (role != "agent" && role != "controller") {
		return
	}
	ip := net.ParseIP(ipStr).To4()
	if ip == nil || !ip.Equal(src.IP.To4()) {
		return // la IP firmada debe ser la IP real de origen
	}
	port, ok := intField(msg["port"])
	if !ok || port < 1 || port > 65535 {
		return
	}
	node := store.Node{ID: id, Role: role, IP: ip.String(), Port: port,
		Model: proto.CleanText(msg["model"], 48), OS: proto.CleanText(msg["os"], 48), LastSeen: now}
	if v, ok := intField(msg["v"]); ok && v >= 2 && role == "agent" {
		node.Signed = true
	}
	if w, _ := msg["wol"].(string); wolcfg.ValidState(w) {
		node.WoL = w
	}
	if m, _ := msg["mac"].(string); m != "" {
		if hw, err := net.ParseMAC(m); err == nil && len(hw) == 6 {
			node.MAC = hw.String()
		}
	}
	if acts, ok := msg["actions"].([]any); ok {
		for _, a := range acts {
			if s, _ := a.(string); s == "shutdown" || s == "suspend" {
				node.Actions = append(node.Actions, s)
			}
		}
	} else if role == "agent" {
		node.Actions = []string{"shutdown"} // agente Python: solo /shutdown
	}
	if rel, ok := msg["relays"].([]any); ok && role == "controller" {
		for i, r := range rel {
			if i >= 8 {
				break
			}
			m, _ := r.(map[string]any)
			name, _ := m["name"].(string)
			agent, _ := m["agent"].(string)
			on, isBool := m["on"].(bool)
			if proto.NameRE.MatchString(name) && proto.IDRE.MatchString(agent) && isBool {
				node.Relays = append(node.Relays, store.Relay{Name: name, Agent: agent, On: on})
			}
		}
	}
	if d.Store.Upsert(node) {
		d.Log.Info("nodo descubierto", "id", id, "role", role, "ip", node.IP, "port", port)
	}
}

func intField(v any) (int, bool) {
	f, ok := v.(float64)
	if !ok || f != float64(int(f)) {
		return 0, false
	}
	return int(f), true
}
