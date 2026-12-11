package executor

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// Local access is injectable only by tests or an administrator-approved transport.
type guardedTransport struct {
	next  http.RoundTripper
	local bool
}

func (g guardedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !g.local && (r.URL.Scheme != "https" || (r.URL.Port() != "" && r.URL.Port() != "443")) {
		return nil, errors.New("HTTPS provider endpoint required")
	}
	if order, ok := r.Context().Value(orderKey{}).([]string); ok {
		tr, yes := g.next.(*http.Transport)
		if !yes {
			return nil, errors.New("ordered transport unavailable")
		}
		return orderedRoundTrip(r.Context(), r, tr, order)
	}
	return g.next.RoundTrip(r)
}
func NewClient(allowLocal bool) *http.Client {
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ResponseHeaderTimeout: 30 * time.Second, IdleConnTimeout: 60 * time.Second, MaxIdleConns: 100}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, errors.New("empty DNS")
		}
		for _, ip := range ips {
			if !allowLocal && !publicIP(ip) {
				return nil, errors.New("disallowed provider address")
			}
		}
		var last error
		for _, ip := range ips {
			c, e := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if e == nil {
				return c, nil
			}
			last = e
		}
		return nil, last
	}
	return &http.Client{Transport: guardedTransport{next: tr, local: allowLocal}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "64:ff9b::/96", "2002::/16"} {
		if netip.MustParsePrefix(s).Contains(ip) {
			return false
		}
	}
	return true
}
