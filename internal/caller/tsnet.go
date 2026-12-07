package caller

import (
	"net/http"
	"strings"

	"tailscale.com/client/local"
)

// WhoIs resolves a request to the tailnet device that sent it, through the tsnet node's local API.
type WhoIs struct {
	Client *local.Client
}

func (w WhoIs) Resolve(r *http.Request) (Device, error) {
	res, err := w.Client.WhoIs(r.Context(), r.RemoteAddr)
	if err != nil {
		return Device{}, err
	}
	if res == nil || res.Node == nil {
		return Device{}, ErrUnknown
	}
	return Device{Name: machineName(res.Node.Name, res.Node.ComputedName)}, nil
}

// machineName takes the first label of the MagicDNS name ("my-phone.tail1234.ts.net." → "my-phone"),
// falling back to the computed name.
func machineName(fqdn, computed string) string {
	if n, _, _ := strings.Cut(strings.TrimSuffix(fqdn, "."), "."); n != "" {
		return n
	}
	return computed
}
