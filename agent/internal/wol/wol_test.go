package wol

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestParseMAC(t *testing.T) {
	for _, in := range []string{"7c:76:35:8d:2d:72", "7C-76-35-8D-2D-72", "7c76358d2d72", " 7c:76:35:8d:2d:72 "} {
		hw, err := ParseMAC(in)
		if err != nil || hw.String() != "7c:76:35:8d:2d:72" {
			t.Errorf("%q: %v %v", in, hw, err)
		}
	}
	for _, in := range []string{"", "zz:76:35:8d:2d:72", "7c:76:35:8d:2d", "ff:ff:ff:ff:ff:ff", "01:00:5e:00:00:01",
		"00:11:22:33:44:55:66:77"} {
		if _, err := ParseMAC(in); err == nil {
			t.Errorf("%q: deberia fallar", in)
		}
	}
}

func TestMagicPacket(t *testing.T) {
	hw, _ := ParseMAC("1c:f6:4c:3b:6d:95")
	p := MagicPacket(hw)
	if len(p) != 102 || !bytes.Equal(p[:6], bytes.Repeat([]byte{0xff}, 6)) {
		t.Fatalf("cabecera incorrecta: % x", p[:6])
	}
	for i := 0; i < 16; i++ {
		if !bytes.Equal(p[6+i*6:12+i*6], hw) {
			t.Fatalf("repeticion %d incorrecta", i)
		}
	}
}

func TestSendDelivers(t *testing.T) {
	// En el puerto 9 no podemos escuchar sin root; se envia a 127.0.0.1 y se
	// comprueba que Send no falla y que devuelve error sin destinos validos.
	hw, _ := ParseMAC("1c:f6:4c:3b:6d:95")
	ln, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9})
	if err == nil {
		defer ln.Close()
	}
	if err := Send(hw, []string{"127.0.0.1"}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if ln != nil {
		_ = ln.SetReadDeadline(time.Now().Add(time.Second))
		buf := make([]byte, 200)
		n, _, err := ln.ReadFromUDP(buf)
		if err != nil || !bytes.Equal(buf[:n], MagicPacket(hw)) {
			t.Fatalf("paquete recibido incorrecto: %v", err)
		}
	}
	if err := Send(hw, []string{"no-es-ip"}); err == nil {
		t.Fatal("deberia fallar sin direcciones validas")
	}
}
