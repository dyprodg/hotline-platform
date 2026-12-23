// Package integrations provides the mock-only Data Actions executor, in-process
// mock responder, SSRF egress guard, secret redaction, blueprint fixtures, and
// webhook delivery hub for Hotline Platform v4.
//
// In mock-only mode no external network egress is permitted: every request must
// target api.MockHost (mock.hotline.internal) and is answered in-process with
// zero sockets opened.
package integrations

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/dyprodg/hotline-platform/internal/ops/api"
)

const (
	// MaxResponseBytes caps response bodies read from mock or guarded clients.
	MaxResponseBytes int64 = 256 << 10 // 256 KiB

	// MaxRequestTimeout caps total HTTP request duration.
	MaxRequestTimeout = 10 * time.Second
)

// Sentinel errors returned by the egress guard and mock-only transport.
var (
	ErrNonMockHost     = errors.New("integrations: external host blocked in mock-only mode")
	ErrBlockedAddress  = errors.New("integrations: address blocked by SSRF egress guard")
	ErrRedirectBlocked = errors.New("integrations: redirects are disabled")
	ErrInvalidURL      = errors.New("integrations: invalid URL")
)

type cidrRule struct {
	net    *net.IPNet
	reason string
}

var blockedCIDRs = mustCompileCIDRs([]struct {
	cidr   string
	reason string
}{
	{"0.0.0.0/8", "unspecified/this-network"},
	{"10.0.0.0/8", "RFC 1918 private"},
	{"100.64.0.0/10", "CGNAT shared address space"},
	{"127.0.0.0/8", "IPv4 loopback"},
	{"169.254.0.0/16", "IPv4 link-local / cloud metadata"},
	{"172.16.0.0/12", "RFC 1918 private"},
	{"192.168.0.0/16", "RFC 1918 private"},
	{"224.0.0.0/4", "IPv4 multicast"},
	{"240.0.0.0/4", "IPv4 reserved"},
	{"::/128", "IPv6 unspecified"},
	{"::1/128", "IPv6 loopback"},
	{"64:ff9b::/96", "NAT64 well-known prefix"},
	{"fc00::/7", "IPv6 unique local address"},
	{"fe80::/10", "IPv6 link-local"},
	{"ff00::/8", "IPv6 multicast"},
})

func mustCompileCIDRs(entries []struct {
	cidr   string
	reason string
}) []cidrRule {
	rules := make([]cidrRule, 0, len(entries))
	for _, e := range entries {
		_, ipNet, err := net.ParseCIDR(e.cidr)
		if err != nil {
			panic(fmt.Sprintf("invalid CIDR %q: %v", e.cidr, err))
		}
		rules = append(rules, cidrRule{net: ipNet, reason: e.reason})
	}
	return rules
}

// IsBlockedIP reports whether ip falls into any disallowed range for outbound
// egress (loopback, RFC 1918, CGNAT, link-local/metadata, ULA, IPv4-mapped IPv6,
// NAT64, multicast, or unspecified).
func IsBlockedIP(ip net.IP) (bool, string) {
	if ip == nil {
		return true, "nil IP"
	}
	if v4 := ip.To4(); v4 != nil {
		return checkCIDRs(v4)
	}
	return checkCIDRs(ip)
}

// isBlockedAddrString parses a literal IP string with net/netip so true
// IPv4-mapped IPv6 addresses (e.g. ::ffff:93.184.216.34) are distinguished from
// plain IPv4 addresses.
func isBlockedAddrString(raw string) (bool, string, bool) {
	addr, err := netip.ParseAddr(strings.Trim(raw, "[]"))
	if err != nil {
		return false, "", false
	}
	if addr.Is4In6() {
		unmapped := addr.Unmap()
		if blocked, reason := checkCIDRs(net.IP(unmapped.AsSlice())); blocked {
			return true, "IPv4-mapped IPv6 (" + reason + ")", true
		}
		return true, "IPv4-mapped IPv6", true
	}
	blocked, reason := checkCIDRs(net.IP(addr.AsSlice()))
	return blocked, reason, true
}

func checkCIDRs(ip net.IP) (bool, string) {
	for _, r := range blockedCIDRs {
		if r.net.Contains(ip) {
			return true, r.reason
		}
	}
	return false, ""
}

// IsBlockedHost reports whether host is a disallowed hostname such as localhost,
// Kubernetes internal suffixes (*.svc, *.cluster.local), or a blocked literal IP.
func IsBlockedHost(host string) bool {
	h := strings.TrimSpace(strings.ToLower(strings.TrimSuffix(host, ".")))
	if h == "" {
		return true
	}
	if h == "localhost" ||
		strings.HasSuffix(h, ".localhost") ||
		strings.HasSuffix(h, ".svc") ||
		strings.HasSuffix(h, ".cluster.local") ||
		h == "metadata.google.internal" {
		return true
	}
	if blocked, _, ok := isBlockedAddrString(h); ok {
		return blocked
	}
	return false
}

// EgressGuard validates target URLs and dialed IP addresses to defend against
// SSRF, DNS rebinding, and redirect chains.
type EgressGuard struct {
	// AllowHTTP permits plain http:// (for tests only; default false).
	AllowHTTP bool
	// AllowMockHost permits api.MockHost even though it is not a public host.
	AllowMockHost bool
	// ExtraBlockedCIDRs optionally adds cluster pod/service CIDRs.
	ExtraBlockedCIDRs []*net.IPNet
}

// ControlFunc returns a net.Dialer.Control callback that validates the actual
// resolved IP address immediately before the socket connects, defeating DNS
// rebinding between URL validation and connection.
func (g *EgressGuard) ControlFunc() func(network, address string, c syscall.RawConn) error {
	return func(_ string, address string, _ syscall.RawConn) error {
		return g.CheckAddr(address)
	}
}

// CheckAddr validates a host:port address string (as passed to net.Dialer.Control).
func (g *EgressGuard) CheckAddr(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	if blocked, reason, ok := isBlockedAddrString(host); ok {
		if blocked {
			return fmt.Errorf("%w: %s (%s)", ErrBlockedAddress, host, reason)
		}
		ip := net.ParseIP(strings.Trim(host, "[]"))
		for _, extra := range g.ExtraBlockedCIDRs {
			if extra != nil && ip != nil && extra.Contains(ip) {
				return fmt.Errorf("%w: %s (cluster CIDR %s)", ErrBlockedAddress, ip, extra.String())
			}
		}
		return nil
	}
	if IsBlockedHost(host) {
		return fmt.Errorf("%w: host %q", ErrBlockedAddress, host)
	}
	return fmt.Errorf("%w: unparsed IP %q", ErrBlockedAddress, host)
}

// CheckURL validates scheme, userinfo, port, and hostname constraints.
func (g *EgressGuard) CheckURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidURL, err)
	}
	if u.User != nil {
		return fmt.Errorf("%w: userinfo not allowed", ErrInvalidURL)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("%w: missing host", ErrInvalidURL)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && (!g.AllowHTTP || scheme != "http") {
		return fmt.Errorf("%w: scheme %q not allowed", ErrInvalidURL, u.Scheme)
	}

	if g.AllowMockHost && host == api.MockHost {
		return nil
	}

	if port := u.Port(); port != "" && port != "443" {
		return fmt.Errorf("%w: port %q not allowed", ErrBlockedAddress, port)
	}
	if IsBlockedHost(host) {
		return fmt.Errorf("%w: host %q", ErrBlockedAddress, host)
	}
	return nil
}

// NewGuardedTransport returns an http.Transport configured with the SSRF
// Control callback, no environment proxy, and bounded timeouts.
// Note: in mock-only mode the platform never uses this transport to dial out.
func (g *EgressGuard) NewGuardedTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   g.ControlFunc(),
	}
	return &http.Transport{
		Proxy:                 nil, // never inherit HTTP_PROXY / HTTPS_PROXY
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
	}
}

// NoRedirect prevents http.Client from following any HTTP redirect.
func NoRedirect(_ *http.Request, _ []*http.Request) error {
	return ErrRedirectBlocked
}

// MockOnlyRoundTripper guarantees that only requests targeting api.MockHost
// are dispatched to the underlying in-process RoundTripper. Any other host is
// rejected immediately with ErrNonMockHost.
type MockOnlyRoundTripper struct {
	Next http.RoundTripper
}

// RoundTrip implements http.RoundTripper.
func (m *MockOnlyRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, ErrInvalidURL
	}
	if req.URL.User != nil {
		return nil, fmt.Errorf("%w: userinfo not allowed", ErrInvalidURL)
	}
	host := strings.ToLower(req.URL.Hostname())
	if host != api.MockHost {
		return nil, fmt.Errorf("%w: %q (only %q allowed)", ErrNonMockHost, host, api.MockHost)
	}
	if m.Next == nil {
		return nil, errors.New("integrations: mock responder not configured")
	}
	return m.Next.RoundTrip(req)
}

// NewMockHTTPClient returns an http.Client restricted exclusively to
// api.MockHost with redirects disabled and a bounded timeout.
func NewMockHTTPClient(responder http.RoundTripper, timeout time.Duration) *http.Client {
	if timeout <= 0 || timeout > MaxRequestTimeout {
		timeout = MaxRequestTimeout
	}
	return &http.Client{
		Transport:     &MockOnlyRoundTripper{Next: responder},
		CheckRedirect: NoRedirect,
		Timeout:       timeout,
	}
}

// ReadLimitedBody reads at most limit bytes from r.
func ReadLimitedBody(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = MaxResponseBytes
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("integrations: response body exceeds %d bytes", limit)
	}
	return data, nil
}

// ContextOrBackground ensures a non-nil context.
func ContextOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
