// Package pushfake stands in for a browser's push service and for the browser: it takes the pushes
// the Console sends and opens them with keys of its own, as a browser would (RFC 8291).
package pushfake

import (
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
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darukristian16/mac-remote-dev/internal/push"
)

var enc = base64.RawURLEncoding

// Service is a push service on a loopback https address.
type Service struct {
	srv      *httptest.Server
	mu       sync.Mutex
	browsers map[string]*Browser
}

// Push is one notification as the browser got it.
type Push struct {
	Header  http.Header
	Message push.Message
}

// Browser is one subscription: its keys and what arrived.
type Browser struct {
	endpoint string
	key      *ecdh.PrivateKey
	auth     []byte
	got      chan Push
	mu       sync.Mutex
	status   int
}

// New starts a push service that stops with the test.
func New(t *testing.T) *Service {
	s := &Service{browsers: map[string]*Browser{}}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		b := s.browsers[r.URL.Path]
		s.mu.Unlock()
		if b == nil || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		m, err := b.open(body)
		if err != nil {
			t.Errorf("the browser could not open a push: %v", err)
		}
		b.got <- Push{Header: r.Header.Clone(), Message: m}
		b.mu.Lock()
		defer b.mu.Unlock()
		w.WriteHeader(b.status)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// Client trusts the service's certificate.
func (s *Service) Client() *http.Client { return s.srv.Client() }

// Allowed reports whether host is this service.
func (s *Service) Allowed(host string) bool { return "https://"+host == s.srv.URL }

// Browser makes a new subscription on the service.
func (s *Service) Browser(t *testing.T) *Browser {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	s.mu.Lock()
	defer s.mu.Unlock()
	path := "/send/" + strconv.Itoa(len(s.browsers))
	b := &Browser{endpoint: s.srv.URL + path, key: key, auth: auth, got: make(chan Push, 32), status: http.StatusCreated}
	s.browsers[path] = b
	return b
}

// Subscription is what the page sends the Console.
func (b *Browser) Subscription() push.Subscription {
	return push.Subscription{Endpoint: b.endpoint, P256dh: enc.EncodeToString(b.key.PublicKey().Bytes()), Auth: enc.EncodeToString(b.auth)}
}

// Status sets what the service answers for this subscription from now on.
func (b *Browser) Status(code int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.status = code
}

// Received waits for the next push.
func (b *Browser) Received(t *testing.T) Push {
	t.Helper()
	select {
	case p := <-b.got:
		return p
	case <-time.After(3 * time.Second):
		t.Fatal("no push arrived")
		return Push{}
	}
}

// Nothing fails if a push arrives within a short wait.
func (b *Browser) Nothing(t *testing.T) {
	t.Helper()
	select {
	case p := <-b.got:
		t.Fatalf("unexpected push %+v", p.Message)
	case <-time.After(200 * time.Millisecond):
	}
}

// open decrypts one aes128gcm record with the browser's keys.
func (b *Browser) open(body []byte) (m push.Message, err error) {
	if len(body) < 21+65 {
		return m, io.ErrUnexpectedEOF
	}
	salt, rs, n := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if int(rs) < len(body)-21-n || n != 65 {
		return m, io.ErrShortBuffer
	}
	from, record := body[21:21+n], body[21+n:]
	sender, err := ecdh.P256().NewPublicKey(from)
	if err != nil {
		return m, err
	}
	shared, err := b.key.ECDH(sender)
	if err != nil {
		return m, err
	}
	info := "WebPush: info\x00" + string(b.key.PublicKey().Bytes()) + string(from)
	ikm, err := hkdf.Key(sha256.New, shared, b.auth, info, 32)
	if err != nil {
		return m, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return m, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return m, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return m, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return m, err
	}
	plain, err := gcm.Open(nil, nonce, record, nil)
	if err != nil {
		return m, err
	}
	i := strings.LastIndexByte(string(plain), 2) // the last record's delimiter
	if i < 0 {
		return m, io.ErrUnexpectedEOF
	}
	return m, json.Unmarshal(plain[:i], &m)
}

// CheckVAPID fails unless header is a VAPID Authorization signed by publicKey for this service
// (RFC 8292).
func (s *Service) CheckVAPID(t *testing.T, header, publicKey string) {
	t.Helper()
	rest, ok := strings.CutPrefix(header, "vapid t=")
	token, key, found := strings.Cut(rest, ", k=")
	if !ok || !found || key != publicKey {
		t.Fatalf("Authorization %q", header)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q", token)
	}
	var claims struct {
		Aud, Sub string
		Exp      int64
	}
	c, _ := enc.DecodeString(parts[1])
	if err := json.Unmarshal(c, &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Aud != s.srv.URL || !strings.HasPrefix(claims.Sub, "mailto:") {
		t.Fatalf("claims %+v", claims)
	}
	if d := time.Until(time.Unix(claims.Exp, 0)); d <= 0 || d > 24*time.Hour {
		t.Fatalf("expires in %v", d)
	}
	sig, _ := enc.DecodeString(parts[2])
	raw, _ := enc.DecodeString(publicKey)
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
	if err != nil || len(sig) != 64 {
		t.Fatalf("key %v, signature of %d bytes", err, len(sig))
	}
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("the signature does not verify")
	}
}
