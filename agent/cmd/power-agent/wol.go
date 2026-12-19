package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"power-control/agent/internal/service"
	"power-control/agent/internal/wolcfg"
)

var stateText = map[string]string{
	wolcfg.On:          "ACTIVADO: los demas nodos pueden encender este equipo",
	wolcfg.Off:         "SOPORTADO pero DESACTIVADO (activalo con 'power-agent wol enable')",
	wolcfg.Unsupported: "NO SOPORTADO: la tarjeta de red de la LAN no admite Wake-on-LAN; no se podra encender este equipo por red",
	wolcfg.Unknown:     "DESCONOCIDO: no se pudo comprobar (ver la nota de cada interfaz)",
}

var supportText = map[string]string{"yes": "soportado", "no": "sin soporte", "unknown": "?"}

func printWoL(w io.Writer, st wolcfg.Status) {
	fmt.Fprintln(w, "Wake-on-LAN:", stateText[st.State])
	for _, i := range st.Ifaces {
		on := "desactivado"
		if i.Enabled {
			on = "activado"
		}
		if i.Supported != "yes" {
			on = "-"
		}
		lan := ""
		if i.LAN {
			lan = "  <- LAN"
		}
		fmt.Fprintf(w, "  %-14s %-8s %-17s %-11s %-11s%s\n", i.Name, i.Kind, i.MAC, supportText[i.Supported], on, lan)
		if i.Note != "" {
			fmt.Fprintln(w, "                 "+i.Note)
		}
	}
	for _, n := range st.Notes {
		fmt.Fprintln(w, "  nota:", n)
	}
}

// wolCmd: "power-agent wol" muestra el estado; "power-agent wol enable" lo activa.
func wolCmd(args []string) error {
	switch {
	case len(args) == 0 || args[0] == "status":
		st := wolcfg.Check()
		printWoL(os.Stdout, st)
		if st.State == wolcfg.Unsupported {
			return errors.New("este equipo no soporta Wake-on-LAN")
		}
		return nil
	case args[0] == "enable":
		if err := service.RequireAdmin(); err != nil {
			return err
		}
		st, err := enableWoL()
		printWoL(os.Stdout, st)
		return err
	default:
		return fmt.Errorf("uso: power-agent wol [status|enable]")
	}
}

// enableWoL activa WoL, lo informa y guarda wol-keep en la configuracion del
// servicio para que el agente lo reactive al arrancar.
func enableWoL() (wolcfg.Status, error) {
	before := wolcfg.Check()
	if before.State == wolcfg.Unsupported {
		return before, errors.New("este equipo no soporta Wake-on-LAN: no hay nada que activar")
	}
	st, done, err := wolcfg.Enable()
	for _, d := range done {
		fmt.Println("==>", d)
	}
	if err != nil {
		return st, err
	}
	if st.State == wolcfg.On {
		if err := setConfigKey(service.DefaultPaths().Config, "wol-keep", "true"); err != nil {
			fmt.Println("AVISO: no se pudo guardar wol-keep:", err)
		}
	}
	if len(done) == 0 && st.State == wolcfg.On {
		fmt.Println("==> Wake-on-LAN ya estaba activado")
	}
	return st, nil
}

// setConfigKey cambia una opcion en el archivo de configuracion si ya existe
// (si no hay servicio instalado, no crea nada).
func setConfigKey(path, key, value string) error {
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	c, err := loadConfig(path)
	if err != nil {
		return err
	}
	if c[key] == value {
		return nil
	}
	c[key] = value
	return saveConfig(path, c)
}

// askYes pregunta s/n en una terminal (Enter = si).
func askYes(q string) bool {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return false
	}
	fmt.Print(q + " [S/n]: ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(line))
	return a == "" || a == "s" || a == "si" || a == "sí" || a == "y" || a == "yes"
}
