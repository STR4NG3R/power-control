package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"power-control/agent/internal/auth"
)

const (
	sessionTTL     = 12 * time.Hour
	maxSessions    = 64
	loginWindow    = time.Minute
	loginMaxPerMin = 10 // intentos (buenos o malos) por minuto, en total
)

// Sessions guarda las sesiones del dashboard en memoria y recarga las
// credenciales cuando cambia el archivo (p. ej. tras "power-agent passwd"),
// cerrando entonces todas las sesiones.
type Sessions struct {
	Path string // archivo de credenciales
	Now  func() time.Time

	mu       sync.Mutex
	creds    *auth.Credentials
	loadErr  error
	stamp    string // contenido del archivo la ultima vez (~150 bytes)
	sessions map[string]session
	attempts []time.Time
}

type session struct {
	user    string
	expires time.Time
}

func (s *Sessions) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// refresh relee el archivo si cambio. Debe llamarse con s.mu tomado. Se compara
// el contenido (no la fecha): dos cambios en el mismo segundo tambien se notan.
func (s *Sessions) refresh() {
	b, err := os.ReadFile(s.Path)
	st := string(b)
	if err != nil {
		st = "\x00" + err.Error()
	}
	if s.sessions != nil && st == s.stamp {
		return
	}
	first := s.sessions == nil
	s.stamp = st
	s.creds, s.loadErr = auth.Load(s.Path)
	if !first && len(s.sessions) > 0 {
		s.sessions = map[string]session{} // contrasena cambiada: todos fuera
	}
	if s.sessions == nil {
		s.sessions = map[string]session{}
	}
}

// Configured dice si hay un usuario creado (y su error si el archivo no es valido).
func (s *Sessions) Configured() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refresh()
	if errors.Is(s.loadErr, auth.ErrNotConfigured) {
		return false, nil
	}
	return s.loadErr == nil, s.loadErr
}

// Check devuelve el usuario de una sesion valida.
func (s *Sessions) Check(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refresh()
	if s.creds == nil || len(id) != 64 {
		return "", false
	}
	now := s.now()
	for k, v := range s.sessions {
		if now.After(v.expires) {
			delete(s.sessions, k)
		}
	}
	for k, v := range s.sessions {
		// Comparacion en tiempo constante del identificador de sesion.
		if subtle.ConstantTimeCompare([]byte(k), []byte(id)) == 1 && v.user == s.creds.User {
			return v.user, true
		}
	}
	return "", false
}

var errRateLimited = errors.New("demasiados intentos; espera un minuto")

// Login verifica las credenciales y crea una sesion.
func (s *Sessions) Login(user, pass string) (string, error) {
	s.mu.Lock()
	s.refresh()
	now := s.now()
	kept := s.attempts[:0]
	for _, t := range s.attempts {
		if now.Sub(t) < loginWindow {
			kept = append(kept, t)
		}
	}
	s.attempts = kept
	if len(s.attempts) >= loginMaxPerMin {
		s.mu.Unlock()
		return "", errRateLimited
	}
	s.attempts = append(s.attempts, now)
	creds, loadErr := s.creds, s.loadErr
	s.mu.Unlock()

	if creds == nil {
		if loadErr == nil {
			loadErr = auth.ErrNotConfigured
		}
		return "", loadErr
	}
	// El hash (lento a proposito) se calcula sin el lock.
	if !creds.Verify(user, pass) {
		return "", errors.New("usuario o contrasena incorrectos")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sessions) >= maxSessions {
		var oldest string
		for k, v := range s.sessions {
			if oldest == "" || v.expires.Before(s.sessions[oldest].expires) {
				oldest = k
			}
		}
		delete(s.sessions, oldest)
	}
	s.sessions[id] = session{user: creds.User, expires: s.now().Add(sessionTTL)}
	return id, nil
}

func (s *Sessions) Logout(id string) {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

// ------------------------------------------------------------------ HTTP

// La cookie lleva el puerto en el nombre: las cookies no se aislan por puerto,
// y asi dos agentes en el mismo equipo (pruebas) no se pisan la sesion.
func (s *Server) cookieName() string { return "pa_session_" + strconv.Itoa(s.LocalPort) }

func (s *Server) sessionUser(r *http.Request) (string, bool) {
	if s.NoAuth {
		return "", true
	}
	c, err := r.Cookie(s.cookieName())
	if err != nil {
		return "", false
	}
	return s.Sessions.Check(c.Value)
}

// requireSession protege el dashboard y la API local.
func (s *Server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.sessionUser(r); ok {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			writeHeaders(w)
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		writeJSON(w, 401, map[string]string{"error": "inicia sesion"})
	})
}

func (s *Server) apiAuthStatus(w http.ResponseWriter, r *http.Request) {
	if s.NoAuth {
		writeJSON(w, 200, map[string]any{"configured": true, "logged_in": true, "auth": false})
		return
	}
	ok, err := s.Sessions.Configured()
	user, logged := s.sessionUser(r)
	resp := map[string]any{"configured": ok, "logged_in": logged, "auth": true}
	if logged {
		resp["user"] = user
	}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, 200, resp)
}

func (s *Server) apiLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil || json.Unmarshal(body, &req) != nil {
		writeJSON(w, 400, map[string]string{"error": "JSON invalido"})
		return
	}
	if s.NoAuth {
		writeJSON(w, 200, map[string]string{"status": "ok"})
		return
	}
	id, err := s.Sessions.Login(req.User, req.Password)
	switch {
	case errors.Is(err, errRateLimited):
		writeJSON(w, 429, map[string]string{"error": err.Error()})
		return
	case errors.Is(err, auth.ErrNotConfigured):
		writeJSON(w, 503, map[string]string{"error": "aun no hay usuario: ejecuta 'power-agent passwd' como administrador"})
		return
	case err != nil:
		s.Log.Warn("inicio de sesion fallido en el dashboard", "user", req.User)
		writeJSON(w, 401, map[string]string{"error": err.Error()})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: id, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(sessionTTL.Seconds())})
	s.Log.Info("inicio de sesion en el dashboard", "user", req.User)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *Server) apiLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookieName()); err == nil && !s.NoAuth {
		s.Sessions.Logout(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookieName(), Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
