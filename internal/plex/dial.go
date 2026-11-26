package plex

import (
	"context"
	"net"
	"net/http"
	"regexp"
	"strings"
)

// plexDirectIPv4 matches "192-168-1-42.<hash>.plex.direct" and captures the dashed IP.
var plexDirectIPv4 = regexp.MustCompile(`^(\d{1,3}-\d{1,3}-\d{1,3}-\d{1,3})\.[0-9a-f]+\.plex\.direct$`)

// plexDirectAddr returns the IP:port a plex.direct address stands for, or addr
// unchanged. The IP is in the name, so no DNS lookup is needed: resolvers with
// DNS-rebind protection (routers, Tailscale MagicDNS, Pi-hole) drop the
// private answers, which hid every local connection.
func plexDirectAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	m := plexDirectIPv4.FindStringSubmatch(strings.ToLower(host))
	if m == nil {
		return addr
	}
	ip := net.ParseIP(strings.ReplaceAll(m[1], "-", "."))
	if ip == nil {
		return addr
	}
	return net.JoinHostPort(ip.String(), port)
}

// Transport is the HTTP transport for Plex servers. TLS still checks the
// certificate against the plex.direct name.
var Transport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	d := &net.Dialer{Timeout: ConnectTimeout}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return d.DialContext(ctx, network, plexDirectAddr(addr))
	}
	return t
}()
