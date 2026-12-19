package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/term"

	"power-control/agent/internal/auth"
	"power-control/agent/internal/service"
)

// passwd crea o cambia el usuario y la contrasena del dashboard.
//
//	power-agent passwd                  pregunta usuario y contrasena (dos veces)
//	power-agent passwd --user ana       cambia tambien el nombre de usuario
//	echo 'clave' | power-agent passwd   sin terminal: lee la contrasena de stdin
func passwd(args []string) error {
	fs := flag.NewFlagSet("passwd", flag.ContinueOnError)
	user := fs.String("user", "", "nombre de usuario (por defecto, el actual o 'admin')")
	file := fs.String("auth-file", service.DefaultPaths().Auth, "archivo de credenciales del dashboard")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("argumento inesperado: %q", fs.Arg(0))
	}
	if *file == service.DefaultPaths().Auth {
		if err := service.RequireAdmin(); err != nil {
			return err
		}
	}
	existed := false
	if _, err := os.Stat(*file); err == nil {
		existed = true
	}
	if err := setPassword(*file, *user); err != nil {
		return err
	}
	if existed {
		fmt.Println("==> contrasena cambiada; las sesiones abiertas del dashboard se cerraron")
	} else {
		fmt.Println("==> usuario del dashboard creado")
	}
	return nil
}

// setPassword pide los datos y escribe el archivo de credenciales.
func setPassword(path, user string) error {
	current := ""
	if c, err := auth.Load(path); err == nil {
		current = c.User
	}
	interactive := term.IsTerminal(int(os.Stdin.Fd()))
	if user == "" {
		user = current
		if user == "" {
			user = "admin"
		}
		if interactive {
			fmt.Printf("Usuario del dashboard [%s]: ", user)
			line, err := bufio.NewReader(os.Stdin).ReadString('\n')
			if err != nil {
				return err
			}
			if v := strings.TrimSpace(line); v != "" {
				user = v
			}
		}
	}
	if !auth.UserRE.MatchString(user) {
		return errors.New("usuario invalido (letras, numeros, '.', '_' o '-'; max. 32)")
	}

	var pass string
	if interactive {
		for {
			fmt.Printf("Contrasena (min. %d caracteres): ", auth.MinPassword)
			p1, err := service.ReadSecret()
			fmt.Println()
			if err != nil {
				return err
			}
			if err := auth.CheckPassword(user, p1); err != nil {
				fmt.Println("  " + err.Error())
				continue
			}
			fmt.Print("Repite la contrasena: ")
			p2, err := service.ReadSecret()
			fmt.Println()
			if err != nil {
				return err
			}
			if p1 != p2 {
				fmt.Println("  no coinciden, intenta de nuevo")
				continue
			}
			pass = p1
			break
		}
	} else {
		// Sin terminal (scripts): una linea por stdin, sin confirmacion.
		p, err := service.ReadSecret()
		if err != nil {
			return err
		}
		pass = p
	}
	creds, err := auth.New(user, pass)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return service.WritePrivate(path, []byte(creds.Line()))
}
