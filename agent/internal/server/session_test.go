package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"power-control/agent/internal/auth"
)

func writeCreds(t *testing.T, path, user, pass string) {
	t.Helper()
	c, err := auth.New(user, pass)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(c.Line()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func authServer(t *testing.T) (*Server, string) {
	t.Helper()
	s, _ := newServer("laptop", "shutdown", "suspend")
	s.NoAuth = false
	path := filepath.Join(t.TempDir(), "auth")
	s.Sessions = &Sessions{Path: path}
	return s, path
}

func login(t *testing.T, h http.Handler, user, pass string) (*httptest.ResponseRecorder, *http.Cookie) {
	t.Helper()
	w := serve(h, localReq("POST", "/api/login", `{"user":"`+user+`","password":"`+pass+`"}`))
	for _, c := range w.Result().Cookies() {
		if strings.HasPrefix(c.Name, "pa_session_") && c.Value != "" {
			return w, c
		}
	}
	return w, nil
}

func withCookie(r *http.Request, c *http.Cookie) *http.Request {
	r.AddCookie(c)
	return r
}

func TestNotConfigured(t *testing.T) {
	s, _ := authServer(t)
	h := s.LocalHandler()
	if w := serve(h, localReq("GET", "/api/nodes", "")); w.Code != 401 {
		t.Fatalf("API sin usuario creado: %d", w.Code)
	}
	w := serve(h, localReq("GET", "/api/auth", ""))
	if !strings.Contains(w.Body.String(), `"configured":false`) {
		t.Fatalf("estado: %s", w.Body.String())
	}
	if w, _ := login(t, h, "admin", "lo-que-sea-123"); w.Code != 503 {
		t.Fatalf("login sin usuario creado: %d", w.Code)
	}
}

func TestLoginFlow(t *testing.T) {
	s, path := authServer(t)
	writeCreds(t, path, "admin", "clave-segura-123")
	h := s.LocalHandler()

	// Sin sesion: / redirige al login y la API responde 401. El login y su CSS si se sirven.
	if w := serve(h, localReq("GET", "/", "")); w.Code != 303 || w.Header().Get("Location") != "/login" {
		t.Fatalf("/ sin sesion: %d %s", w.Code, w.Header().Get("Location"))
	}
	for _, p := range []string{"/api/nodes", "/api/stats", "/app.js"} {
		if w := serve(h, localReq("GET", p, "")); w.Code != 401 {
			t.Errorf("%s sin sesion: %d", p, w.Code)
		}
	}
	if w := serve(h, localReq("POST", "/api/nodes/laptop/power", `{"action":"suspend"}`)); w.Code != 401 {
		t.Fatalf("accion sin sesion: %d", w.Code)
	}
	for _, p := range []string{"/login", "/login.js", "/app.css"} {
		if w := serve(h, localReq("GET", p, "")); w.Code != 200 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}

	if w, c := login(t, h, "admin", "incorrecta-123"); w.Code != 401 || c != nil {
		t.Fatalf("contrasena mala: %d %v", w.Code, c)
	}
	if w, c := login(t, h, "otro", "clave-segura-123"); w.Code != 401 || c != nil {
		t.Fatalf("usuario malo: %d %v", w.Code, c)
	}
	w, c := login(t, h, "admin", "clave-segura-123")
	if w.Code != 200 || c == nil {
		t.Fatalf("login correcto: %d", w.Code)
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie insegura: %+v", c)
	}
	if w := serve(h, withCookie(localReq("GET", "/api/nodes", ""), c)); w.Code != 200 {
		t.Fatalf("con sesion: %d", w.Code)
	}
	if w := serve(h, withCookie(localReq("GET", "/", ""), c)); w.Code != 200 {
		t.Fatalf("/ con sesion: %d", w.Code)
	}
	if w := serve(h, withCookie(localReq("GET", "/api/auth", ""), c)); !strings.Contains(w.Body.String(), `"user":"admin"`) {
		t.Fatalf("auth: %s", w.Body.String())
	}
	forged := &http.Cookie{Name: c.Name, Value: strings.Repeat("a", 64)}
	if w := serve(h, withCookie(localReq("GET", "/api/nodes", ""), forged)); w.Code != 401 {
		t.Fatalf("cookie inventada: %d", w.Code)
	}

	// Logout invalida la sesion en el servidor (no solo la cookie).
	serve(h, withCookie(localReq("POST", "/api/logout", "{}"), c))
	if w := serve(h, withCookie(localReq("GET", "/api/nodes", ""), c)); w.Code != 401 {
		t.Fatalf("tras logout: %d", w.Code)
	}
}

func TestLoginStillGuarded(t *testing.T) {
	s, path := authServer(t)
	writeCreds(t, path, "admin", "clave-segura-123")
	h := s.LocalHandler()
	r := localReq("POST", "/api/login", `{"user":"admin","password":"clave-segura-123"}`)
	r.Header.Set("Origin", "http://evil.example")
	if w := serve(h, r); w.Code != 403 {
		t.Fatalf("login desde otro origen: %d", w.Code)
	}
	r = localReq("POST", "/api/login", "")
	r.Body = http.NoBody
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if w := serve(h, r); w.Code != 415 {
		t.Fatalf("login por formulario: %d", w.Code)
	}
}

func TestPasswordChangeLogsEveryoneOut(t *testing.T) {
	s, path := authServer(t)
	writeCreds(t, path, "admin", "clave-segura-123")
	h := s.LocalHandler()
	_, c := login(t, h, "admin", "clave-segura-123")
	if c == nil {
		t.Fatal("sin sesion")
	}
	writeCreds(t, path, "admin", "clave-nueva-456") // lo que hace "power-agent passwd"
	if w := serve(h, withCookie(localReq("GET", "/api/nodes", ""), c)); w.Code != 401 {
		t.Fatalf("sesion vieja tras cambiar la contrasena: %d", w.Code)
	}
	if w, _ := login(t, h, "admin", "clave-segura-123"); w.Code != 401 {
		t.Fatalf("contrasena vieja: %d", w.Code)
	}
	if w, c := login(t, h, "admin", "clave-nueva-456"); w.Code != 200 || c == nil {
		t.Fatalf("contrasena nueva: %d", w.Code)
	}
}

func TestSessionExpires(t *testing.T) {
	s, path := authServer(t)
	writeCreds(t, path, "admin", "clave-segura-123")
	now := time.Now()
	s.Sessions.Now = func() time.Time { return now }
	h := s.LocalHandler()
	_, c := login(t, h, "admin", "clave-segura-123")
	now = now.Add(sessionTTL + time.Second)
	if w := serve(h, withCookie(localReq("GET", "/api/nodes", ""), c)); w.Code != 401 {
		t.Fatalf("sesion caducada: %d", w.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	s, path := authServer(t)
	writeCreds(t, path, "admin", "clave-segura-123")
	now := time.Now()
	s.Sessions.Now = func() time.Time { return now }
	h := s.LocalHandler()
	for i := 0; i < loginMaxPerMin; i++ {
		if w, _ := login(t, h, "admin", "mala-mala-mala"); w.Code != 401 {
			t.Fatalf("intento %d: %d", i, w.Code)
		}
	}
	// Bloqueado incluso con la contrasena buena.
	if w, _ := login(t, h, "admin", "clave-segura-123"); w.Code != 429 {
		t.Fatalf("sin limite: %d", w.Code)
	}
	now = now.Add(loginWindow)
	if w, c := login(t, h, "admin", "clave-segura-123"); w.Code != 200 || c == nil {
		t.Fatalf("tras esperar: %d", w.Code)
	}
}
