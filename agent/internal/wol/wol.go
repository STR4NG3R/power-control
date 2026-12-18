// Package wol envia paquetes magicos de Wake-on-LAN.
package wol

import (
	"errors"
	"fmt"
	"net"
	"strings"
)

// ParseMAC acepta aa:bb:cc:dd:ee:ff, aa-bb-..., o 12 hex seguidos.
func ParseMAC(s string) (net.HardwareAddr, error) {
	s = strings.TrimSpace(s)
	if len(s) == 12 {
		var b strings.Builder
		for i := 0; i < 12; i += 2 {
			if i > 0 {
				b.WriteByte(':')
			}
			b.WriteString(s[i : i+2])
		}
		s = b.String()
	}
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 {
		return nil, fmt.Errorf("MAC invalida: %q", s)
	}
	if hw[0]&1 == 1 {
		return nil, errors.New("MAC multicast/broadcast no valida para WoL")
	}
	return hw, nil
}

// MagicPacket construye 6 x 0xFF seguido de la MAC 16 veces (102 bytes).
func MagicPacket(hw net.HardwareAddr) []byte {
	p := make([]byte, 0, 102)
	for i := 0; i < 6; i++ {
		p = append(p, 0xff)
	}
	for i := 0; i < 16; i++ {
		p = append(p, hw...)
	}
	return p
}

// Send envia el paquete magico a cada direccion de broadcast, en los puertos 9 y 7.
// Devuelve error solo si no se pudo enviar ninguno.
func Send(hw net.HardwareAddr, broadcasts []string) error {
	if len(broadcasts) == 0 {
		broadcasts = []string{"255.255.255.255"}
	}
	pkt := MagicPacket(hw)
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return err
	}
	defer conn.Close()
	var lastErr error
	sent := 0
	for _, b := range broadcasts {
		ip := net.ParseIP(b)
		if ip == nil {
			continue
		}
		for _, port := range []int{9, 7} {
			if _, err := conn.WriteToUDP(pkt, &net.UDPAddr{IP: ip, Port: port}); err != nil {
				lastErr = err
				continue
			}
			sent++
		}
	}
	if sent == 0 {
		if lastErr == nil {
			lastErr = errors.New("sin direcciones de broadcast")
		}
		return lastErr
	}
	return nil
}
