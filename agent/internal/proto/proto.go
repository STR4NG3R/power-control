// Package proto implementa el protocolo PA1 compartido con el ESP32 y el agente
// Python original, y la firma de las peticiones HTTP entre nodos.
//
// Paquete UDP:  "PA1 <hmac_hex> <json>"
//
//	hmac = HMAC-SHA256(k, json),  k = HMAC-SHA256(token, "power-agent/discovery/v1")
//
// Peticion HTTP firmada (solo entre agentes Go):
//
//	X-PA-Time: <unix s>   X-PA-Nonce: <32 hex>   X-PA-To: <id destino>
//	X-PA-Sig:  HMAC-SHA256(ka, "PA1-HTTP\n" METHOD "\n" PATH "\n" TO "\n" TIME "\n" NONCE "\n" sha256hex(body))
//	ka = HMAC-SHA256(token, "power-agent/api/v1")
package proto

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

const (
	MaxPacket       = 1024
	discoveryCtx    = "power-agent/discovery/v1"
	apiCtx          = "power-agent/api/v1"
	magic           = "PA1"
	HeaderTime      = "X-PA-Time"
	HeaderNonce     = "X-PA-Nonce"
	HeaderTo        = "X-PA-To"
	HeaderSignature = "X-PA-Sig"
)

var (
	NonceRE = regexp.MustCompile(`^[0-9a-f]{32}$`)
	IDRE    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,63}$`)
	NameRE  = regexp.MustCompile(`^[A-Za-z0-9._ -]{1,32}$`)
)

// Keys son las claves derivadas del token compartido. El token nunca viaja por UDP.
type Keys struct {
	Discovery []byte
	API       []byte
}

func DeriveKeys(token []byte) Keys {
	return Keys{Discovery: mac(token, []byte(discoveryCtx)), API: mac(token, []byte(apiCtx))}
}

func mac(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

// NewNonce devuelve 16 bytes aleatorios en hex (32 caracteres).
func NewNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err) // sin entropia no hay nada seguro que hacer
	}
	return hex.EncodeToString(b)
}

// Pack serializa y firma un mensaje de descubrimiento.
func Pack(key []byte, msg any) ([]byte, error) {
	body, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	sig := hex.EncodeToString(mac(key, body))
	out := make([]byte, 0, len(magic)+2+len(sig)+len(body))
	out = append(out, magic...)
	out = append(out, ' ')
	out = append(out, sig...)
	out = append(out, ' ')
	return append(out, body...), nil
}

// Unpack verifica la firma y devuelve el JSON; nil si el paquete no es valido.
func Unpack(key, data []byte) map[string]any {
	if len(data) > MaxPacket {
		return nil
	}
	parts := bytes.SplitN(data, []byte(" "), 3)
	if len(parts) != 3 || string(parts[0]) != magic || len(parts[1]) != 64 {
		return nil
	}
	got := bytes.ToLower(parts[1])
	want := []byte(hex.EncodeToString(mac(key, parts[2])))
	if !hmac.Equal(got, want) {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal(parts[2], &obj); err != nil {
		return nil
	}
	return obj
}

// HTTPSignature calcula la firma de una peticion entre nodos.
func HTTPSignature(apiKey []byte, method, path, to string, ts int64, nonce string, body []byte) string {
	sum := sha256.Sum256(body)
	canon := strings.Join([]string{"PA1-HTTP", method, path, to, strconv.FormatInt(ts, 10), nonce,
		hex.EncodeToString(sum[:])}, "\n")
	return hex.EncodeToString(mac(apiKey, []byte(canon)))
}

// EqualHex compara firmas hex en tiempo constante (sin distinguir mayusculas).
func EqualHex(a, b string) bool {
	return hmac.Equal([]byte(strings.ToLower(a)), []byte(strings.ToLower(b)))
}

// CleanText deja solo caracteres imprimibles ASCII y recorta a `limit`.
func CleanText(v any, limit int) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= limit {
			break
		}
		if r >= 0x20 && r < 0x7f {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}
