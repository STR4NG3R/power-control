package discovery

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"power-control/agent/internal/netutil"
	"power-control/agent/internal/proto"
	"power-control/agent/internal/store"
)

var keys = proto.DeriveKeys([]byte("token-de-prueba-0123456789abcdef"))

func init() {
	// Las pruebas usan loopback como si fuera la LAN.
	_, n, _ := net.ParseCIDR("127.0.0.0/8")
	netutil.ExtraLANs = []netutil.LAN{{Iface: "lo-test", IP: net.IPv4(127, 0, 0, 1), Net: n,
		Broadcast: net.IPv4(127, 255, 255, 255)}}
	netutil.Invalidate()
}

// fakeESP32 es un socket que se comporta como el componente power_discovery.
type fakeESP32 struct {
	t    *testing.T
	conn *net.UDPConn
}

func newFake(t *testing.T) *fakeESP32 {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &fakeESP32{t: t, conn: c}
}

func (f *fakeESP32) port() int { return f.conn.LocalAddr().(*net.UDPAddr).Port }

func (f *fakeESP32) send(to int, key []byte, msg any) {
	pkt, err := proto.Pack(key, msg)
	if err != nil {
		f.t.Fatal(err)
	}
	f.sendRaw(to, pkt)
}

func (f *fakeESP32) sendRaw(to int, pkt []byte) {
	if _, err := f.conn.WriteToUDP(pkt, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: to}); err != nil {
		f.t.Fatal(err)
	}
}

// recv devuelve el siguiente mensaje valido, o nil si no llega en `wait`.
func (f *fakeESP32) recv(wait time.Duration) (map[string]any, *net.UDPAddr) {
	_ = f.conn.SetReadDeadline(time.Now().Add(wait))
	buf := make([]byte, 2048)
	for {
		n, src, err := f.conn.ReadFromUDP(buf)
		if err != nil {
			return nil, nil
		}
		if m := proto.Unpack(keys.Discovery, buf[:n]); m != nil {
			return m, src
		}
	}
}

// recvType espera un mensaje de tipo t ("q" o "r"), ignorando los demas.
func (f *fakeESP32) recvType(typ string, wait time.Duration) (map[string]any, *net.UDPAddr) {
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		m, src := f.recv(time.Until(deadline))
		if m != nil && m["t"] == typ {
			return m, src
		}
	}
	return nil, nil
}

func startAgent(t *testing.T, peerPort int) (*Discovery, int) {
	t.Helper()
	st, _ := store.Open("")
	d := &Discovery{Key: keys.Discovery, Port: 0, BroadcastPort: peerPort, Interval: time.Hour, Store: st,
		Self: Self{ID: "nas", HTTPPort: 8765, Model: "CM3588", OS: "linux", Actions: []string{"shutdown"},
			WoL: func() string { return "off" }},
		Targets: func() []string { return []string{"127.0.0.1"} }}
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.conn.Close() })
	return d, d.conn.LocalAddr().(*net.UDPAddr).Port
}

func TestAgentAnswersESP32Query(t *testing.T) {
	esp := newFake(t)
	_, agentPort := startAgent(t, esp.port())
	esp.recvType("q", 2*time.Second) // consulta inicial del agente

	nonce := proto.NewNonce()
	esp.send(agentPort, keys.Discovery, map[string]any{"t": "q", "n": nonce, "from": "power-control"})
	r, _ := esp.recvType("r", 2*time.Second)
	if r == nil {
		t.Fatal("el agente no respondio")
	}
	// Campos que exige power_discovery.cpp: role=agent, id valido, ip == IP de origen, puerto 1..65535.
	if r["wol"] != "off" {
		t.Fatalf("no anuncia el estado de WoL: %v", r["wol"])
	}
	if r["n"] != nonce || r["role"] != "agent" || r["id"] != "nas" || r["ip"] != "127.0.0.1" || r["port"] != 8765.0 {
		t.Fatalf("respuesta incompatible con el ESP32: %v", r)
	}
	b, _ := json.Marshal(r)
	if len(b)+69 > proto.MaxPacket {
		t.Fatalf("respuesta de %d bytes: excede el buffer del ESP32", len(b)+69)
	}

	// Replay: la misma consulta no se responde dos veces.
	esp.send(agentPort, keys.Discovery, map[string]any{"t": "q", "n": nonce, "from": "power-control"})
	if r, _ := esp.recvType("r", 300*time.Millisecond); r != nil {
		t.Fatal("respondio a un replay")
	}
	// Firma con otro token: ignorado.
	other := proto.DeriveKeys([]byte("otro-token-0123456789abcdef"))
	esp.send(agentPort, other.Discovery, map[string]any{"t": "q", "n": proto.NewNonce(), "from": "x"})
	if r, _ := esp.recvType("r", 300*time.Millisecond); r != nil {
		t.Fatal("respondio a una consulta con firma invalida")
	}
}

func TestAgentLearnsESP32AndPeers(t *testing.T) {
	esp := newFake(t)
	d, agentPort := startAgent(t, esp.port())
	q, _ := esp.recvType("q", 2*time.Second)
	if q == nil {
		t.Fatal("el agente no envio su consulta")
	}
	nonce := q["n"].(string)
	esp.send(agentPort, keys.Discovery, map[string]any{"t": "r", "n": nonce, "role": "controller",
		"id": "power-control", "ip": "127.0.0.1", "port": 80, "model": "ESP32 power-control",
		"relays": []any{map[string]any{"name": "nas_power", "agent": "nas", "on": true},
			map[string]any{"name": "<bad>", "agent": "x", "on": true}}})
	// Un agente Go que anuncia su MAC y sus acciones.
	esp.send(agentPort, keys.Discovery, map[string]any{"t": "r", "n": nonce, "role": "agent", "id": "laptop",
		"ip": "127.0.0.1", "port": 8765, "v": 2, "mac": "7C:76:35:8D:2D:72", "actions": []any{"suspend", "rm -rf"},
		"wol": "unsupported"})
	// Un agente Python (sin "v" ni "actions").
	esp.send(agentPort, keys.Discovery, map[string]any{"t": "r", "n": nonce, "role": "agent", "id": "opi",
		"ip": "127.0.0.1", "port": 8765})

	deadline := time.Now().Add(2 * time.Second)
	for len(d.Store.List()) < 3 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	ctrl, ok := d.Store.Get("power-control")
	if !ok || ctrl.Role != "controller" || len(ctrl.Relays) != 1 || ctrl.Relays[0].Name != "nas_power" {
		t.Fatalf("ESP32 mal registrado: %+v", ctrl)
	}
	lap, ok := d.Store.Get("laptop")
	if !ok || !lap.Signed || lap.MAC != "7c:76:35:8d:2d:72" || strings.Join(lap.Actions, ",") != "suspend" {
		t.Fatalf("agente Go mal registrado: %+v", lap)
	}
	opi, ok := d.Store.Get("opi")
	if lap.WoL != "unsupported" {
		t.Fatalf("wol no leido: %q", lap.WoL)
	}
	if !ok || opi.Signed || opi.WoL != "" || strings.Join(opi.Actions, ",") != "shutdown" {
		t.Fatalf("agente Python mal registrado: %+v", opi)
	}
	if !d.Online(opi) {
		t.Fatal("recien visto deberia estar online")
	}
}

func TestResponsesRejected(t *testing.T) {
	esp := newFake(t)
	d, agentPort := startAgent(t, esp.port())
	q, _ := esp.recvType("q", 2*time.Second)
	nonce := q["n"].(string)
	bad := []map[string]any{
		{"t": "r", "n": proto.NewNonce(), "role": "agent", "id": "a1", "ip": "127.0.0.1", "port": 1}, // nonce ajeno
		{"t": "r", "n": nonce, "role": "agent", "id": "a2", "ip": "10.0.0.9", "port": 1},             // IP falsa
		{"t": "r", "n": nonce, "role": "root", "id": "a3", "ip": "127.0.0.1", "port": 1},             // rol
		{"t": "r", "n": nonce, "role": "agent", "id": "a b", "ip": "127.0.0.1", "port": 1},           // id
		{"t": "r", "n": nonce, "role": "agent", "id": "a5", "ip": "127.0.0.1", "port": 70000},        // puerto
		{"t": "r", "n": nonce, "role": "agent", "id": "a6", "ip": "127.0.0.1", "port": 1.5},          // puerto
		{"t": "r", "n": nonce, "role": "agent", "id": "nas", "ip": "127.0.0.1", "port": 1},           // yo mismo
	}
	for _, m := range bad {
		esp.send(agentPort, keys.Discovery, m)
	}
	time.Sleep(300 * time.Millisecond)
	if l := d.Store.List(); len(l) != 0 {
		t.Fatalf("se aceptaron respuestas invalidas: %+v", l)
	}
}

func TestNonLANSourceIgnored(t *testing.T) {
	st, _ := store.Open("")
	d := &Discovery{Key: keys.Discovery, Store: st, Self: Self{ID: "nas"}, pending: map[string]time.Time{},
		seen: map[string]time.Time{}, rate: map[string]*window{}}
	nonce := proto.NewNonce()
	d.pending[nonce] = time.Now()
	pkt, _ := proto.Pack(keys.Discovery, map[string]any{"t": "r", "n": nonce, "role": "agent", "id": "evil",
		"ip": "100.64.1.2", "port": 8765})
	d.handle(pkt, &net.UDPAddr{IP: net.ParseIP("100.64.1.2"), Port: 8766}) // IP de Tailscale/CGNAT
	if len(st.List()) != 0 {
		t.Fatal("se acepto un nodo fuera de la LAN")
	}
}

func TestRateLimit(t *testing.T) {
	d := &Discovery{rate: map[string]*window{}}
	now := time.Now()
	for i := 0; i < rateMax; i++ {
		if !d.rateOK("1.2.3.4", now) {
			t.Fatalf("rechazo prematuro en %d", i)
		}
	}
	if d.rateOK("1.2.3.4", now) {
		t.Fatal("no limito")
	}
	if !d.rateOK("1.2.3.4", now.Add(rateWindow)) {
		t.Fatal("la ventana no se reinicio")
	}
}
