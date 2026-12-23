package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"ask-board/internal/inbox"
)

func unb64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEncryptMatchesRFC8291(t *testing.T) {
	as, err := ecdh.P256().NewPrivateKey(unb64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt(
		[]byte("When I grow up, I want to be a watermelon"),
		unb64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		unb64(t, "BTBZMqHH6r4Tts7J_aSIgg"),
		unb64(t, "DGv6ra1nlYgDCS1FRnbzlw"),
		as,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := unb64(t, "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN")
	if !bytes.Equal(got, want) {
		t.Fatalf("body\n got %x\nwant %x", got, want)
	}
}

type device struct {
	sub  inbox.Subscription
	key  *ecdh.PrivateKey
	auth []byte
}

func newDevice(t *testing.T, endpoint string) device {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	enc := base64.RawURLEncoding.EncodeToString
	return device{
		sub:  inbox.Subscription{Endpoint: endpoint, P256dh: enc(key.PublicKey().Bytes()), Auth: enc(auth)},
		key:  key,
		auth: auth,
	}
}

// decrypt reads one aes128gcm record (RFC 8188) the way a browser does (RFC 8291 Section 3).
func (d device) decrypt(t *testing.T, body []byte) []byte {
	t.Helper()
	if len(body) < 86 || binary.BigEndian.Uint32(body[16:20]) != 4096 || body[20] != 65 {
		t.Fatalf("header %x: want a salt, rs 4096 and a 65-byte key", body[:min(len(body), 86)])
	}
	salt, asPublic := body[:16], body[21:86]
	as, err := ecdh.P256().NewPublicKey(asPublic)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := d.key.ECDH(as)
	if err != nil {
		t.Fatal(err)
	}
	ikm, _ := hkdf.Key(sha256.New, secret, d.auth, "WebPush: info\x00"+string(d.key.PublicKey().Bytes())+string(asPublic), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[86:], nil)
	if err != nil || len(plain) == 0 || plain[len(plain)-1] != 2 {
		t.Fatalf("record does not open to text and the delimiter 0x02: %v", err)
	}
	return plain[:len(plain)-1]
}

func signingKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSendSignsAndEncrypts(t *testing.T) {
	var header http.Header
	var method, path string
	var body []byte
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header, method, path = r.Header.Clone(), r.Method, r.URL.Path
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	key := signingKey(t)
	d := newDevice(t, srv.URL+"/push/device1")

	before := time.Now()
	gone, err := Sender{Key: key, Client: srv.Client()}.Send(context.Background(), d.sub,
		Alert{Title: strings.Repeat("א", 150), Body: strings.Repeat("b", 300), URL: "/#q7"})
	if err != nil || gone {
		t.Fatalf("gone %v, err %v", gone, err)
	}

	if method != http.MethodPost || path != "/push/device1" {
		t.Fatalf("%s %s, want POST /push/device1", method, path)
	}
	for name, want := range map[string]string{
		"TTL": "86400", "Urgency": "high", "Content-Encoding": "aes128gcm", "Content-Type": "application/octet-stream",
	} {
		if got := header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	token, k, ok := strings.Cut(header.Get("Authorization"), ", k=")
	token, vapid := strings.CutPrefix(token, "vapid t=")
	if !ok || !vapid {
		t.Fatalf("Authorization %q", header.Get("Authorization"))
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), unb64(t, k))
	if err != nil || !pub.Equal(&key.PublicKey) {
		t.Fatalf("k is not the signing key's public key: %v", err)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("JWT %q", token)
	}
	if h := string(unb64(t, parts[0])); h != `{"typ":"JWT","alg":"ES256"}` {
		t.Errorf("JWT header %s", h)
	}
	sig := unb64(t, parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatalf("the JWT signature does not verify with k")
	}
	var claims map[string]any
	if err := json.Unmarshal(unb64(t, parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	exp, _ := claims["exp"].(float64)
	if len(claims) != 3 || claims["aud"] != srv.URL || claims["sub"] != "mailto:ask-board@example.com" ||
		int64(exp) < before.Unix() || int64(exp) > time.Now().Add(time.Hour).Unix() {
		t.Fatalf("claims %v", claims)
	}

	var alert map[string]string
	if err := json.Unmarshal(d.decrypt(t, body), &alert); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"title": strings.Repeat("א", 100), "body": strings.Repeat("b", 200), "url": "/#q7"}
	if !reflect.DeepEqual(alert, want) {
		t.Fatalf("alert %v, want %v", alert, want)
	}
}

func TestSendStatuses(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		gone   bool
		err    string
	}{
		{201, "", false, ""},
		{404, "", true, ""},
		{410, "", true, ""},
		{500, `{"reason":"X"}`, false, "push: status 500 X"},
	} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(c.status)
			io.WriteString(w, c.body)
		}))
		gone, err := Sender{Key: signingKey(t), Client: srv.Client()}.Send(context.Background(), newDevice(t, srv.URL).sub, Alert{Title: "T"})
		srv.Close()
		if gone != c.gone || (err == nil) != (c.err == "") || err != nil && err.Error() != c.err {
			t.Errorf("status %d: gone %v, err %v; want gone %v, err %q", c.status, gone, err, c.gone, c.err)
		}
	}
}

func TestSendTransportErrorHidesEndpoint(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	client := srv.Client()
	d := newDevice(t, srv.URL+"/device-token-123")
	srv.Close()
	gone, err := Sender{Key: signingKey(t), Client: client}.Send(context.Background(), d.sub, Alert{Title: "T"})
	if gone || err == nil || strings.Contains(err.Error(), "device-token-123") {
		t.Fatalf("gone %v, err %v; want an error without the endpoint", gone, err)
	}
}

func TestAlertTexts(t *testing.T) {
	q := inbox.Question{ID: 7, Title: "Which index?", Project: "garden"}
	if got, want := NewQuestion(q), (Alert{Title: "New question · garden", Body: "Which index?", URL: "/#q7"}); got != want {
		t.Errorf("NewQuestion = %+v, want %+v", got, want)
	}
	if got, want := Reply(q), (Alert{Title: "Reply · garden", Body: "Which index?", URL: "/#q7"}); got != want {
		t.Errorf("Reply = %+v, want %+v", got, want)
	}
}
