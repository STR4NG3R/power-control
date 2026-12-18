package proto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// Vector generado con el agente Python original (power-agent.py) para fijar la
// compatibilidad byte a byte con el ESP32:
//
//	k = hmac.new(b"token-de-prueba-0123456789abcdef", b"power-agent/discovery/v1", sha256).digest()
//	hmac.new(k, b'{"t":"q","n":"00112233445566778899aabbccddeeff","from":"esp"}', sha256).hexdigest()
const (
	testToken = "token-de-prueba-0123456789abcdef"
	vecBody   = `{"t":"q","n":"00112233445566778899aabbccddeeff","from":"esp"}`
)

func pythonSig(token, body string) string {
	k := hmac.New(sha256.New, []byte(token))
	k.Write([]byte(discoveryCtx))
	h := hmac.New(sha256.New, k.Sum(nil))
	h.Write([]byte(body))
	return hex.EncodeToString(h.Sum(nil))
}

// Salida literal de pack_msg() del agente Python con testToken.
const vecPython = "PA1 a43451ef183a298b3b503f64b36a349f2c6b63997f8e6e173b0765c387f946f5 " + vecBody

func TestPythonVector(t *testing.T) {
	keys := DeriveKeys([]byte(testToken))
	if Unpack(keys.Discovery, []byte(vecPython)) == nil {
		t.Fatal("el paquete generado por el agente Python no se acepta")
	}
	if "PA1 "+pythonSig(testToken, vecBody)+" "+vecBody != vecPython {
		t.Fatal("la derivacion de claves no coincide con la del agente Python")
	}
}

func TestUnpackAcceptsPythonAndESP32Packets(t *testing.T) {
	keys := DeriveKeys([]byte(testToken))
	sig := pythonSig(testToken, vecBody)
	for _, s := range []string{sig, strings.ToUpper(sig)} { // el ESP32 acepta hex en mayusculas
		msg := Unpack(keys.Discovery, []byte("PA1 "+s+" "+vecBody))
		if msg == nil || msg["from"] != "esp" || msg["t"] != "q" {
			t.Fatalf("paquete valido rechazado: %v", msg)
		}
	}
}

func TestPackIsVerifiableByPython(t *testing.T) {
	keys := DeriveKeys([]byte(testToken))
	pkt, err := Pack(keys.Discovery, map[string]any{"t": "r", "n": "00112233445566778899aabbccddeeff"})
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(string(pkt), " ", 3)
	if parts[0] != "PA1" || len(parts[1]) != 64 {
		t.Fatalf("formato inesperado: %q", pkt)
	}
	if parts[1] != pythonSig(testToken, parts[2]) {
		t.Fatal("la firma no coincide con la del agente Python")
	}
}

func TestUnpackRejects(t *testing.T) {
	keys := DeriveKeys([]byte(testToken))
	good := "PA1 " + pythonSig(testToken, vecBody) + " " + vecBody
	other := DeriveKeys([]byte("otro-token-0123456789abcdef"))
	cases := map[string]struct {
		key  []byte
		data string
	}{
		"otro token":       {other.Discovery, good},
		"cuerpo alterado":  {keys.Discovery, strings.Replace(good, "esp", "evil", 1)},
		"sin magic":        {keys.Discovery, "XX1" + good[3:]},
		"firma corta":      {keys.Discovery, "PA1 abcd " + vecBody},
		"no es objeto":     {keys.Discovery, "PA1 " + pythonSig(testToken, "[1,2]") + " [1,2]"},
		"demasiado grande": {keys.Discovery, good + strings.Repeat(" ", MaxPacket)},
		"vacio":            {keys.Discovery, ""},
	}
	for name, c := range cases {
		if Unpack(c.key, []byte(c.data)) != nil {
			t.Errorf("%s: aceptado", name)
		}
	}
}

func TestKeysAreSeparated(t *testing.T) {
	k := DeriveKeys([]byte(testToken))
	if hmac.Equal(k.API, k.Discovery) || hmac.Equal(k.API, []byte(testToken)) {
		t.Fatal("las claves derivadas deben ser distintas entre si y del token")
	}
}

func TestHTTPSignatureBindsEveryField(t *testing.T) {
	k := DeriveKeys([]byte(testToken)).API
	base := HTTPSignature(k, "POST", "/v1/power", "nas", 100, "n1", []byte(`{"action":"shutdown"}`))
	variants := []string{
		HTTPSignature(k, "GET", "/v1/power", "nas", 100, "n1", []byte(`{"action":"shutdown"}`)),
		HTTPSignature(k, "POST", "/v1/stats", "nas", 100, "n1", []byte(`{"action":"shutdown"}`)),
		HTTPSignature(k, "POST", "/v1/power", "opi", 100, "n1", []byte(`{"action":"shutdown"}`)),
		HTTPSignature(k, "POST", "/v1/power", "nas", 101, "n1", []byte(`{"action":"shutdown"}`)),
		HTTPSignature(k, "POST", "/v1/power", "nas", 100, "n2", []byte(`{"action":"shutdown"}`)),
		HTTPSignature(k, "POST", "/v1/power", "nas", 100, "n1", []byte(`{"action":"suspend"}`)),
	}
	for i, v := range variants {
		if v == base {
			t.Errorf("variante %d produce la misma firma", i)
		}
	}
	if !EqualHex(base, strings.ToUpper(base)) {
		t.Error("EqualHex debe ignorar mayusculas")
	}
}

func TestCleanText(t *testing.T) {
	if got := CleanText("a\x00b<script>\u00e9"+strings.Repeat("x", 100), 10); got != "ab<script>" {
		t.Fatalf("got %q", got)
	}
	if CleanText(42, 10) != "" {
		t.Fatal("no-string debe dar vacio")
	}
}
