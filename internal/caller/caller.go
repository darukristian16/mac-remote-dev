// Package caller decides which tailnet device sent a request and whether it may use the Console.
//
// The Tailscale access rule (only the Laptop and Phone may reach `console`) is the outer layer;
// this allow-list is the inner one. Every route, the page's own files included, goes through it.
package caller

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// Device is the tailnet device behind a request, named by its tailnet machine name (e.g. "my-phone").
type Device struct {
	Name string
}

// Resolver returns the device that sent a request. In production it asks tsnet (WhoIs);
// tests inject their own.
type Resolver interface {
	Resolve(r *http.Request) (Device, error)
}

// ResolverFunc adapts a function to Resolver.
type ResolverFunc func(r *http.Request) (Device, error)

func (f ResolverFunc) Resolve(r *http.Request) (Device, error) { return f(r) }

// Static resolves every request to the same device. Used by the loopback-only dev mode.
type Static Device

func (s Static) Resolve(*http.Request) (Device, error) { return Device(s), nil }

// ErrUnknown means the resolver could not tell which device sent the request.
var ErrUnknown = errors.New("unknown device")

type ctxKey struct{}

// FromContext returns the device a request was resolved to by Require.
func FromContext(ctx context.Context) (Device, bool) {
	d, ok := ctx.Value(ctxKey{}).(Device)
	return d, ok
}

// Require lets a request through only if its device is on the allow-list; anything else gets 403.
// Names compare case-insensitively.
func Require(allow []string, res Resolver, next http.Handler) http.Handler {
	ok := make(map[string]bool, len(allow))
	for _, n := range allow {
		if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
			ok[n] = true
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d, err := res.Resolve(r)
		if err != nil || !ok[strings.ToLower(d.Name)] {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "This device may not use the Console."})
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, d)))
	})
}
