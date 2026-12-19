package server

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"power-control/agent/internal/store"
)

func nodesResp(t *testing.T, h http.Handler) map[string]nodeView {
	t.Helper()
	var resp struct {
		Nodes []nodeView `json:"nodes"`
	}
	if err := json.Unmarshal(serve(h, localReq("GET", "/api/nodes", "")).Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	out := map[string]nodeView{}
	for _, n := range resp.Nodes {
		out[n.ID] = n
	}
	return out
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("no paso: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestShutdownShowsOfflineAsSoonAsPeerStops(t *testing.T) {
	me, _ := newServer("laptop", "shutdown")
	me.ProbeEvery = 20 * time.Millisecond
	peer, rec := newServer("nas", "shutdown")
	ts := httptest.NewServer(peer.LANHandler())
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
	p, _ := strconv.Atoi(port)
	me.Store.Upsert(store.Node{ID: "nas", Role: "agent", IP: "127.0.0.1", Port: p, Signed: true,
		Actions: []string{"shutdown"}, LastSeen: time.Now()})
	h := me.LocalHandler()

	if w := serve(h, localReq("POST", "/api/nodes/nas/power", `{"action":"shutdown"}`)); w.Code != 202 {
		t.Fatalf("apagar: %d %s", w.Code, w.Body.String())
	}
	rec.wait(t, 1)
	n := nodesResp(t, h)["nas"]
	if n.Pending != TransShutdown || !n.Online {
		t.Fatalf("justo despues: pending=%q online=%v", n.Pending, n.Online)
	}
	ts.Close() // el equipo se apago
	waitFor(t, "offline tras apagar", func() bool {
		n := nodesResp(t, h)["nas"]
		return !n.Online && n.Pending == "" && n.Result == "apagado" && n.ResultOK
	})
	// Aunque el descubrimiento lo vio hace 1 s, sigue offline hasta que vuelva a anunciarse.
	if n := nodesResp(t, h)["nas"]; n.Online {
		t.Fatal("volvio a online sin anunciarse")
	}
	me.Store.Upsert(store.Node{ID: "nas", Role: "agent", IP: "127.0.0.1", Port: p, LastSeen: time.Now().Add(time.Second)})
	if n := nodesResp(t, h)["nas"]; !n.Online {
		t.Fatal("al anunciarse de nuevo deberia estar online")
	}
}

func TestWakeShowsOnlineWhenHealthAnswers(t *testing.T) {
	me, _ := newServer("laptop", "shutdown")
	me.ProbeEvery = 20 * time.Millisecond
	// Nodo apagado: su puerto aun no escucha.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	_, port, _ := net.SplitHostPort(addr)
	p, _ := strconv.Atoi(port)
	me.Store.Upsert(store.Node{ID: "opi", Role: "agent", IP: "127.0.0.1", Port: p, MAC: "02:00:00:00:00:01",
		Signed: true, Actions: []string{"shutdown"}, LastSeen: time.Now().Add(-time.Hour)})
	h := me.LocalHandler()

	if w := serve(h, localReq("POST", "/api/nodes/opi/wake", "{}")); w.Code != 202 {
		t.Fatalf("encender: %d %s", w.Code, w.Body.String())
	}
	if n := nodesResp(t, h)["opi"]; n.Pending != TransWake || n.Online {
		t.Fatalf("despues de enviar WoL: %+v", n)
	}
	time.Sleep(100 * time.Millisecond) // sigue sin responder: sigue "encendiendo"
	if n := nodesResp(t, h)["opi"]; n.Pending != TransWake {
		t.Fatalf("termino antes de tiempo: %+v", n)
	}
	// El equipo arranca y su agente responde.
	peer, _ := newServer("opi", "shutdown")
	ln, err = net.Listen("tcp", addr)
	if err != nil {
		t.Skip("no se pudo reabrir el puerto:", err)
	}
	srv := &http.Server{Handler: peer.LANHandler()}
	go srv.Serve(ln)
	defer srv.Close()
	waitFor(t, "online tras encender", func() bool {
		n := nodesResp(t, h)["opi"]
		return n.Online && n.Pending == "" && n.Result == "encendido"
	})
}

func TestLivenessDetectsPeerGoneWithoutAction(t *testing.T) {
	me, _ := newServer("laptop", "shutdown")
	peer, _ := newServer("mac", "suspend")
	ts := httptest.NewServer(peer.LANHandler())
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
	p, _ := strconv.Atoi(port)
	me.Store.Upsert(store.Node{ID: "mac", Role: "agent", IP: "127.0.0.1", Port: p, LastSeen: time.Now()})
	h := me.LocalHandler()

	me.checkAll()
	if n := nodesResp(t, h)["mac"]; !n.Online {
		t.Fatal("deberia seguir online")
	}
	ts.Close() // apagado desde otro dashboard o con el boton
	me.checkAll()
	if n := nodesResp(t, h)["mac"]; !n.Online {
		t.Fatal("un solo fallo no debe marcarlo offline")
	}
	me.checkAll()
	if n := nodesResp(t, h)["mac"]; n.Online {
		t.Fatal("dos fallos seguidos: deberia estar offline")
	}
}
