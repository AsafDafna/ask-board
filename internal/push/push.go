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
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"ask-board/internal/inbox"
)

const (
	// The push service sees this JWT sub claim, so it is generic on purpose.
	contact    = "mailto:ask-board@example.com"
	recordSize = 4096
)

type Alert struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	URL   string `json:"url"`
}

func NewQuestion(q inbox.Question) Alert {
	return Alert{Title: "New question · " + q.Project, Body: q.Title, URL: fmt.Sprintf("/#q%d", q.ID)}
}

func Reply(q inbox.Question) Alert {
	return Alert{Title: "Reply · " + q.Project, Body: q.Title, URL: fmt.Sprintf("/#q%d", q.ID)}
}

func NewKey(hexKey string) (*ecdsa.PrivateKey, error) {
	b, err := hex.DecodeString(hexKey)
	if err != nil {
		return nil, errors.New("the push signing key is not hex")
	}
	return ecdsa.ParseRawPrivateKey(elliptic.P256(), b)
}

func PublicKey(k *ecdsa.PrivateKey) string {
	b, _ := k.PublicKey.Bytes()
	return base64.RawURLEncoding.EncodeToString(b)
}

type Sender struct {
	Key    *ecdsa.PrivateKey
	Client *http.Client
}

func (s Sender) Send(ctx context.Context, sub inbox.Subscription, a Alert) (gone bool, err error) {
	payload, _ := json.Marshal(Alert{Title: cut(a.Title, 100), Body: cut(a.Body, 200), URL: a.URL})
	uaPublic, err := base64.RawURLEncoding.DecodeString(sub.P256dh)
	if err != nil {
		return false, errors.New("push: the subscription's p256dh is not base64url")
	}
	auth, err := base64.RawURLEncoding.DecodeString(sub.Auth)
	if err != nil {
		return false, errors.New("push: the subscription's auth is not base64url")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return false, fmt.Errorf("push: %w", err)
	}
	body, err := encrypt(payload, uaPublic, auth, salt, as)
	if err != nil {
		return false, fmt.Errorf("push: %w", err)
	}
	u, err := url.Parse(sub.Endpoint)
	if err != nil {
		return false, errors.New("push: the endpoint is not a URL")
	}
	token, err := s.token(u.Scheme+"://"+u.Host, time.Now())
	if err != nil {
		return false, fmt.Errorf("push: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return false, errors.New("push: the endpoint is not a valid request URL")
	}
	req.Header.Set("TTL", "86400")
	req.Header.Set("Urgency", "high")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "vapid t="+token+", k="+PublicKey(s.Key))
	resp, err := s.Client.Do(req)
	if err != nil {
		// The endpoint's path is the device's push token, so it stays out of the error.
		if ue := (*url.Error)(nil); errors.As(err, &ue) {
			err = ue.Err
		}
		return false, fmt.Errorf("push: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return false, nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return true, nil
	}
	var refusal struct {
		Reason string `json:"reason"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&refusal)
	if reason := inbox.CleanLine(cut(refusal.Reason, 100)); reason != "" {
		return false, fmt.Errorf("push: status %d %s", resp.StatusCode, reason)
	}
	return false, fmt.Errorf("push: status %d", resp.StatusCode)
}

func (s Sender) token(aud string, now time.Time) (string, error) {
	claims, _ := json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}{aud, now.Add(time.Hour).Unix(), contact})
	enc := base64.RawURLEncoding.EncodeToString
	input := enc([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + enc(claims)
	digest := sha256.Sum256([]byte(input))
	r, sv, err := ecdsa.Sign(rand.Reader, s.Key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	sv.FillBytes(sig[32:])
	return input + "." + enc(sig), nil
}

// encrypt makes one aes128gcm record (RFC 8188) as RFC 8291 Section 3 sets out.
func encrypt(payload, uaPublic, auth, salt []byte, as *ecdh.PrivateKey) ([]byte, error) {
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, err
	}
	secret, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := as.PublicKey().Bytes()
	ikm, err := hkdf.Key(sha256.New, secret, auth, "WebPush: info\x00"+string(uaPublic)+string(asPublic), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	header := binary.BigEndian.AppendUint32(append([]byte{}, salt...), recordSize)
	header = append(header, byte(len(asPublic)))
	header = append(header, asPublic...)
	return gcm.Seal(header, nonce, append(payload, 2), nil), nil
}

func cut(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit])
	}
	return s
}
