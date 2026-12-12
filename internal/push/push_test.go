package push_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/darukristian16/mac-remote-dev/internal/push"
	"github.com/darukristian16/mac-remote-dev/internal/testkit/pushfake"
)

func open(t *testing.T, path string, f *pushfake.Service) *push.Service {
	t.Helper()
	p, err := push.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p.Client, p.Allowed = f.Client(), f.Allowed
	return p
}

func TestSendReachesEverySubscriptionEncryptedAndSigned(t *testing.T) {
	f := pushfake.New(t)
	p := open(t, filepath.Join(t.TempDir(), "push.json"), f)
	phone, laptop := f.Browser(t), f.Browser(t)
	for device, b := range map[string]*pushfake.Browser{"phone": phone, "laptop": laptop} {
		if err := p.Subscribe(device, b.Subscription()); err != nil {
			t.Fatal(err)
		}
	}
	m := push.Message{Title: "demo · Done", Body: "All tests pass.", Tag: "5b0c2a8e-1f3d-4c6e-9a7b-2d4e6f8a0b1c", URL: "/?open=session:x"}
	p.Send(context.Background(), m)
	for _, b := range []*pushfake.Browser{phone, laptop} {
		got := b.Received(t)
		if got.Message != m {
			t.Errorf("message %+v, want %+v", got.Message, m)
		}
		h := got.Header
		if h.Get("TTL") == "" || h.Get("Urgency") != "high" || h.Get("Content-Encoding") != "aes128gcm" {
			t.Errorf("headers %v", h)
		}
		if h.Get("Topic") != "5b0c2a8e1f3d4c6e9a7b2d4e6f8a0b1c" {
			t.Errorf("Topic %q", h.Get("Topic"))
		}
		f.CheckVAPID(t, h.Get("Authorization"), p.PublicKey())
	}
}

func TestKeyAndSubscriptionsSurviveARestartInAnOwnerOnlyFile(t *testing.T) {
	f := pushfake.New(t)
	path := filepath.Join(t.TempDir(), "push.json")
	p := open(t, path, f)
	b := f.Browser(t)
	if err := p.Subscribe("phone", b.Subscription()); err != nil {
		t.Fatal(err)
	}
	if err := p.Subscribe("phone", b.Subscription()); err != nil { // again: still one
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", fi.Mode(), err)
	}
	q := open(t, path, f)
	if q.PublicKey() != p.PublicKey() {
		t.Fatal("the key changed")
	}
	q.Send(context.Background(), push.Message{Title: "once"})
	b.Received(t)
	b.Nothing(t)
}

func TestAGoneSubscriptionIsForgotten(t *testing.T) {
	f := pushfake.New(t)
	p := open(t, filepath.Join(t.TempDir(), "push.json"), f)
	b := f.Browser(t)
	if err := p.Subscribe("phone", b.Subscription()); err != nil {
		t.Fatal(err)
	}
	b.Status(http.StatusGone)
	p.Send(context.Background(), push.Message{Title: "one"})
	b.Received(t)
	b.Status(http.StatusCreated)
	p.Send(context.Background(), push.Message{Title: "two"})
	b.Nothing(t)
}

func TestSendOneSaysWhyThePushServiceRefused(t *testing.T) {
	f := pushfake.New(t)
	p := open(t, filepath.Join(t.TempDir(), "push.json"), f)
	b := f.Browser(t)
	sub := b.Subscription()
	if err := p.SendTo(context.Background(), sub.Endpoint, push.Message{Title: "x"}); !errors.Is(err, push.ErrNotSubscribed) {
		t.Fatalf("unknown endpoint: %v", err)
	}
	if err := p.Subscribe("phone", sub); err != nil {
		t.Fatal(err)
	}
	b.Status(http.StatusForbidden)
	if err := p.SendTo(context.Background(), sub.Endpoint, push.Message{Title: "x"}); err == nil {
		t.Fatal("a refusal was not reported")
	}
}

func TestOnlyKnownPushServicesAndWholeKeysAreAccepted(t *testing.T) {
	p, err := push.Open(filepath.Join(t.TempDir(), "push.json"))
	if err != nil {
		t.Fatal(err)
	}
	good := pushfake.New(t).Browser(t).Subscription()
	for endpoint, ok := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc":            true,
		"https://updates.push.services.mozilla.com/wpush/v2": true,
		"https://web.push.apple.com/abc":                     true,
		"http://fcm.googleapis.com/fcm/send/abc":             false,
		"https://example.com/push":                           false,
		"https://fcm.googleapis.com.example.com/push":        false,
		"https://user@fcm.googleapis.com/push":               false,
		"https://127.0.0.1/push":                             false,
		"not a url":                                          false,
	} {
		sub := good
		sub.Endpoint = endpoint
		if err := p.Subscribe("phone", sub); (err == nil) != ok {
			t.Errorf("%s: %v", endpoint, err)
		}
	}
	for _, bad := range []func(*push.Subscription){
		func(s *push.Subscription) { s.P256dh = "AAAA" },
		func(s *push.Subscription) { s.Auth = "AAAA" },
	} {
		sub := good
		sub.Endpoint = "https://fcm.googleapis.com/fcm/send/abc"
		bad(&sub)
		if err := p.Subscribe("phone", sub); err == nil {
			t.Error("a broken key was accepted")
		}
	}
}
