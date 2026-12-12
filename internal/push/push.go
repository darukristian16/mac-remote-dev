// Package push sends Web Push notifications from the Console to the browsers that asked for them
// (RFC 8030, encrypted per RFC 8291, signed per RFC 8292). Its key and the subscriptions are kept in
// one file only the owner can read. Endpoints are device tokens: they are never logged.
package push

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

var enc = base64.RawURLEncoding

// Message is one notification. The service worker (web/public/sw.js) shows it.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	// Tag names what the notification is about: a newer one with the same tag replaces it.
	Tag string `json:"tag,omitempty"`
	// URL is the screen a tap opens, a path of the Console's page.
	URL string `json:"url,omitempty"`
}

// Subscription is what a browser's PushManager gives for one device.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
}

type subscriber struct {
	Subscription
	// Device is the tailnet device that subscribed.
	Device string `json:"device"`
}

type file struct {
	Key  string       `json:"key"`
	Subs []subscriber `json:"subscriptions"`
}

// Refused is why a subscription or a send was turned down, in words the page can show.
type Refused string

func (r Refused) Error() string { return string(r) }

// ErrNotSubscribed means no subscription has that endpoint.
var ErrNotSubscribed = Refused("This device is not subscribed to notifications. Turn them off and on again.")

// maxSubs bounds the list: each is a device the owner turned notifications on for.
const maxSubs = 10

// sendTimeout bounds one send to one push service.
const sendTimeout = 10 * time.Second

// contact is the VAPID "sub": push services ask for one. Not the owner's address.
const contact = "mailto:console@example.com"

// Service holds the Console's push key and subscriptions.
type Service struct {
	// Client sends to the push services. Allowed says which hosts are one. Set both only in tests.
	Client  *http.Client
	Allowed func(host string) bool

	path   string
	key    *ecdsa.PrivateKey
	public string

	mu   sync.Mutex
	subs []subscriber
}

// Open reads the file at path, or makes a new key and file there.
func Open(path string) (*Service, error) {
	s := &Service{path: path, Allowed: knownService,
		Client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	var f file
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("push: %w", err)
	default:
		// A damaged file is left as it is: overwriting it would silently drop every subscription.
		if err := json.Unmarshal(b, &f); err != nil {
			return nil, fmt.Errorf("push: %s is not valid JSON (%v); fix or remove it, then restart the Console", path, err)
		}
	}
	fresh := f.Key == ""
	if fresh {
		if s.key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			return nil, err
		}
	} else {
		raw, err := enc.DecodeString(f.Key)
		if err == nil {
			s.key, err = ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
		}
		if err != nil {
			return nil, fmt.Errorf("push: the key in %s cannot be read: %v", path, err)
		}
	}
	pub, err := s.key.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	s.public, s.subs = enc.EncodeToString(pub), f.Subs
	if fresh {
		if err := s.save(s.subs); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// PublicKey is the applicationServerKey a browser subscribes with.
func (s *Service) PublicKey() string { return s.public }

// knownService reports whether host is one of the push services browsers use. The endpoint comes
// from the page: without this the Console could be made to post to anything the Host can reach.
func knownService(host string) bool {
	if host == "fcm.googleapis.com" {
		return true
	}
	for _, suffix := range []string{".push.services.mozilla.com", ".push.apple.com", ".notify.windows.com"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// Subscribe keeps sub for device, replacing one with the same endpoint.
func (s *Service) Subscribe(device string, sub Subscription) error {
	u, err := url.Parse(sub.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || !s.Allowed(u.Host) || len(sub.Endpoint) > 2048 {
		return Refused("That is not a push service the Console sends to.")
	}
	p, errP := enc.DecodeString(strings.TrimRight(sub.P256dh, "="))
	a, errA := enc.DecodeString(strings.TrimRight(sub.Auth, "="))
	if errP == nil {
		_, errP = ecdh.P256().NewPublicKey(p)
	}
	if errP != nil || errA != nil || len(a) != 16 {
		return Refused("The browser's subscription keys are not valid.")
	}
	sub.P256dh, sub.Auth = enc.EncodeToString(p), enc.EncodeToString(a)
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(s.subs), func(x subscriber) bool { return x.Endpoint == sub.Endpoint })
	next = append(next, subscriber{sub, device})
	if len(next) > maxSubs {
		next = next[len(next)-maxSubs:]
	}
	return s.save(next)
}

// Unsubscribe forgets the subscription with this endpoint, if there is one.
func (s *Service) Unsubscribe(endpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(s.subs), func(x subscriber) bool { return x.Endpoint == endpoint })
	if len(next) == len(s.subs) {
		return nil
	}
	return s.save(next)
}

// save writes the file with subs and, only if that worked, keeps them. Called with s.mu held, or
// before the Service is shared.
func (s *Service) save(subs []subscriber) error {
	raw, err := s.key.Bytes()
	if err != nil {
		return err
	}
	b, err := json.Marshal(file{Key: enc.EncodeToString(raw), Subs: subs})
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".push-*.tmp") // made 0600
	if err != nil {
		return fmt.Errorf("push: %w", err)
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), s.path)
	}
	if err != nil {
		return fmt.Errorf("push: %w", err)
	}
	s.subs = subs
	return nil
}

// Send sends m to every subscription. A failure is logged and the rest still get it.
func (s *Service) Send(ctx context.Context, m Message) {
	s.mu.Lock()
	subs := slices.Clone(s.subs)
	s.mu.Unlock()
	for _, x := range subs {
		if err := s.send(ctx, x.Subscription, m); err != nil {
			log.Printf("push: to %s: %v", x.Device, err)
		}
	}
}

// SendTo sends m to the one subscription with this endpoint and says if that failed.
func (s *Service) SendTo(ctx context.Context, endpoint string, m Message) error {
	s.mu.Lock()
	i := slices.IndexFunc(s.subs, func(x subscriber) bool { return x.Endpoint == endpoint })
	var sub Subscription
	if i >= 0 {
		sub = s.subs[i].Subscription
	}
	s.mu.Unlock()
	if i < 0 {
		return ErrNotSubscribed
	}
	return s.send(ctx, sub, m)
}

func (s *Service) send(ctx context.Context, sub Subscription, m Message) error {
	plain, err := json.Marshal(m)
	if err != nil {
		return err
	}
	p, err := enc.DecodeString(sub.P256dh)
	if err != nil {
		return err
	}
	auth, err := enc.DecodeString(sub.Auth)
	if err != nil {
		return err
	}
	sender, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	body, err := encrypt(plain, p, auth, sender, salt)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("the subscription's address cannot be used")
	}
	token, err := s.token(req.URL.Scheme + "://" + req.URL.Host)
	if err != nil {
		return err
	}
	h := req.Header
	h.Set("Authorization", "vapid t="+token+", k="+s.public)
	h.Set("Content-Encoding", "aes128gcm")
	h.Set("Content-Type", "application/octet-stream")
	h.Set("TTL", "86400")
	h.Set("Urgency", "high") // Android holds back anything less while the Phone sleeps
	if t := topic(m.Tag); t != "" {
		h.Set("Topic", t)
	}
	res, err := s.Client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // without the endpoint
		}
		return fmt.Errorf("the push service did not answer: %v", err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4<<10))
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		if err := s.Unsubscribe(sub.Endpoint); err != nil {
			log.Printf("push: forgetting a gone subscription: %v", err)
		}
		return Refused("The push service no longer knows this device. Turn notifications off and on again.")
	case res.StatusCode < 200 || res.StatusCode > 299:
		return Refused(fmt.Sprintf("The push service refused the notification (%s).", res.Status))
	}
	return nil
}

// token is the VAPID JWT for one push service (RFC 8292), signed ES256 as r then s, 32 bytes each.
func (s *Service) token(audience string) (string, error) {
	claims, err := json.Marshal(map[string]any{"aud": audience, "exp": time.Now().Add(12 * time.Hour).Unix(), "sub": contact})
	if err != nil {
		return "", err
	}
	signed := enc.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + enc.EncodeToString(claims)
	h := sha256.Sum256([]byte(signed))
	r, v, err := ecdsa.Sign(rand.Reader, s.key, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	v.FillBytes(sig[32:])
	return signed + "." + enc.EncodeToString(sig), nil
}

// topic makes a Topic header from a tag (up to 32 base64url characters; a UUID fits without its
// dashes), so a push service drops an undelivered message a newer one replaces.
func topic(tag string) string {
	t := strings.ReplaceAll(tag, "-", "")
	if len(t) > 32 || strings.IndexFunc(t, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_')
	}) >= 0 {
		return ""
	}
	return t
}
