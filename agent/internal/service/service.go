// Package service instala el agente como servicio del sistema (systemd,
// launchd o servicio de Windows) y gestiona el token compartido.
package service

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/term"
)

const Name = "power-agent"

// Paths son las rutas por defecto en cada sistema.
type Paths struct {
	Bin    string // binario instalado
	Token  string // token compartido (0600 / ACL solo admin+SYSTEM)
	State  string // nodos conocidos
	Config string // opciones guardadas por "install" (JSON)
	Auth   string // usuario y hash de la contrasena del dashboard (0600)
	Log    string // log propio del agente; "" = stderr (journald en Linux)
}

// InstallOptions viene de "power-agent install".
type InstallOptions struct {
	Config    string // archivo de opciones; el servicio ejecuta "run --config Config"
	TokenFile string
	TokenFrom string
	Rotate    bool
	LANPort   int
	DiscPort  int
	LocalPort int
}

// LoadToken lee el token y comprueba que solo lo pueda leer el propietario.
func LoadToken(path string) ([]byte, error) {
	if err := checkPrivate(path); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("no puedo leer el token (%s): %w; instala con 'power-agent install'", path, err)
	}
	tok := []byte(strings.TrimSpace(string(b)))
	if len(tok) < 16 {
		return nil, fmt.Errorf("%s: el token debe tener al menos 16 caracteres", path)
	}
	return tok, nil
}

// ensureToken deja el token en path. Orden: --token-from, token existente,
// stdin (pegado), o uno nuevo generado.
func ensureToken(o InstallOptions) error {
	path := o.TokenFile
	if _, err := os.Stat(path); err == nil && !o.Rotate && o.TokenFrom == "" {
		if _, err := LoadToken(path); err != nil {
			return err
		}
		fmt.Println("==> token existente conservado:", path)
		return nil
	}
	var tok string
	if o.TokenFrom != "" {
		b, err := os.ReadFile(o.TokenFrom)
		if err != nil {
			return err
		}
		tok = strings.TrimSpace(string(b))
	} else {
		fmt.Print("Pega el token compartido (el mismo de los otros nodos y del ESP32);\n" +
			"deja vacio para generar uno nuevo: ")
		var err error
		tok, err = ReadSecret()
		fmt.Println()
		if err != nil {
			return err
		}
	}
	generated := false
	if tok == "" {
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		tok, generated = hex.EncodeToString(b), true
	}
	if len(tok) < 16 || strings.ContainsAny(tok, " \t\r\n") {
		return errors.New("el token debe tener al menos 16 caracteres y sin espacios")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := WritePrivate(path, []byte(tok+"\n")); err != nil {
		return err
	}
	if generated {
		fmt.Println("==> token NUEVO guardado en", path)
		fmt.Println("    Usa el mismo en los demas nodos ('power-agent install --token-from ARCHIVO')")
		fmt.Println("    y en agent_token de esphome/secrets.yaml. No se muestra en pantalla.")
	} else {
		fmt.Println("==> token guardado en", path)
	}
	return nil
}

func ReadSecret() (string, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		return strings.TrimSpace(string(b)), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// copySelf copia el ejecutable actual a dst (salvo que ya sea dst).
func copySelf(dst string) error {
	src, err := os.Executable()
	if err != nil {
		return err
	}
	if s, err := filepath.EvalSymlinks(src); err == nil {
		src = s
	}
	if d, err := filepath.EvalSymlinks(dst); err == nil && sameFile(src, d) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		_ = os.Remove(dst) // en Windows Rename no reemplaza
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	fmt.Println("==> binario instalado en", dst)
	return nil
}

func sameFile(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

func printDone(o InstallOptions) {
	fmt.Printf(`==> listo.
    Dashboard y API local: http://127.0.0.1:%d/   (solo desde este equipo)
    Puertos LAN: %d/tcp (API entre nodos) y %d/udp (descubrimiento).
`, o.LocalPort, o.LANPort, o.DiscPort)
}
