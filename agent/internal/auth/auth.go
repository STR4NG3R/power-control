// Package auth guarda y verifica el usuario y la contrasena del dashboard local.
//
// Formato del archivo (una linea):
//
//	usuario:pbkdf2_sha256$<iteraciones>$<salt hex>$<hash hex>
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	MinPassword = 8
	MaxPassword = 1024
	keyLen      = 32
	algo        = "pbkdf2_sha256"
)

// Iterations de PBKDF2-SHA256 (recomendacion OWASP). Variable solo para que las
// pruebas la bajen; Parse acepta las del archivo, sea cual sea el valor actual.
const DefaultIterations = 600_000

var Iterations = DefaultIterations

var UserRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)

// ErrNotConfigured indica que aun no hay usuario (ejecuta "power-agent passwd").
var ErrNotConfigured = errors.New("sin usuario del dashboard")

type Credentials struct {
	User  string
	iters int
	salt  []byte
	hash  []byte
}

// CheckPassword aplica las reglas minimas de contrasena.
func CheckPassword(user, pass string) error {
	switch {
	case !utf8.ValidString(pass):
		return errors.New("la contrasena no es UTF-8 valido")
	case utf8.RuneCountInString(pass) < MinPassword:
		return fmt.Errorf("la contrasena debe tener al menos %d caracteres", MinPassword)
	case len(pass) > MaxPassword:
		return fmt.Errorf("la contrasena no puede superar %d bytes", MaxPassword)
	case strings.EqualFold(pass, user):
		return errors.New("la contrasena no puede ser igual al usuario")
	}
	return nil
}

// New deriva las credenciales con un salt aleatorio.
func New(user, pass string) (*Credentials, error) {
	if !UserRE.MatchString(user) {
		return nil, errors.New("usuario invalido (letras, numeros, '.', '_' o '-'; max. 32)")
	}
	if err := CheckPassword(user, pass); err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	h, err := pbkdf2.Key(sha256.New, pass, salt, Iterations, keyLen)
	if err != nil {
		return nil, err
	}
	return &Credentials{User: user, iters: Iterations, salt: salt, hash: h}, nil
}

// Line serializa las credenciales para el archivo.
func (c *Credentials) Line() string {
	return fmt.Sprintf("%s:%s$%d$%s$%s\n", c.User, algo, c.iters, hex.EncodeToString(c.salt), hex.EncodeToString(c.hash))
}

// Parse lee una linea del archivo.
func Parse(line string) (*Credentials, error) {
	user, spec, ok := strings.Cut(strings.TrimSpace(line), ":")
	parts := strings.Split(spec, "$")
	if !ok || !UserRE.MatchString(user) || len(parts) != 4 || parts[0] != algo {
		return nil, errors.New("formato invalido")
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters < 10_000 || iters > 10_000_000 {
		return nil, errors.New("iteraciones invalidas")
	}
	salt, err1 := hex.DecodeString(parts[2])
	hash, err2 := hex.DecodeString(parts[3])
	if err1 != nil || err2 != nil || len(salt) < 8 || len(hash) != keyLen {
		return nil, errors.New("salt o hash invalidos")
	}
	return &Credentials{User: user, iters: iters, salt: salt, hash: hash}, nil
}

// Load lee el archivo. Devuelve ErrNotConfigured si no existe.
func Load(path string) (*Credentials, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotConfigured
	}
	if err != nil {
		return nil, err
	}
	c, err := Parse(string(b))
	if err != nil {
		return nil, fmt.Errorf("%s: %w; regeneralo con 'power-agent passwd'", path, err)
	}
	return c, nil
}

// Verify compara usuario y contrasena en tiempo constante. Siempre calcula el
// hash, para no revelar por el tiempo de respuesta si el usuario existe.
func (c *Credentials) Verify(user, pass string) bool {
	if len(pass) > MaxPassword {
		pass = pass[:MaxPassword]
	}
	h, err := pbkdf2.Key(sha256.New, pass, c.salt, c.iters, keyLen)
	if err != nil {
		return false
	}
	okUser := subtle.ConstantTimeCompare([]byte(user), []byte(c.User))
	okPass := subtle.ConstantTimeCompare(h, c.hash)
	return okUser&okPass == 1
}
