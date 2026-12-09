package activitypub

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

// errBlockedAddress is returned for a request the federation client refuses:
// one that isn't https, or whose host resolves to an address that isn't
// public, such as a cluster, loopback or cloud metadata address.
var errBlockedAddress = errors.New("address not allowed")

// blockedPrefixes are ranges that netip doesn't already class as private,
// loopback, link-local, multicast or unspecified, but that aren't public.
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // "this network"
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT, also used inside clusters
	netip.MustParsePrefix("192.0.0.0/24"),  // IETF protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
	netip.MustParsePrefix("64:ff9b::/96"),  // NAT64, which can reach private IPv4 addresses
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

// publicAddress reports whether ip is a public unicast address, which the
// federation client may connect to.
func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// newFederationClient returns the client for every request to other servers.
// Users choose many of the URLs it fetches (recipients, follow targets, liked
// objects, the proxy), so it guards against SSRF: it only makes https
// requests, redirects included, and only connects to public addresses. The
// address is checked when connecting, after DNS resolution, so a hostname
// that resolves to an internal address is refused too.
func newFederationClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			addr, err := netip.ParseAddrPort(address)
			if err != nil || !publicAddress(addr.Addr()) {
				return fmt.Errorf("%w: %s", errBlockedAddress, address)
			}
			return nil
		},
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // an HTTP proxy would make the address check meaningless
	transport.DialContext = dialer.DialContext
	return &http.Client{Timeout: 10 * time.Second, Transport: httpsOnly{transport}}
}

// httpsOnly refuses requests that aren't https before passing them on.
type httpsOnly struct{ next http.RoundTripper }

func (h httpsOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" {
		return nil, fmt.Errorf("%w: %s is not https", errBlockedAddress, r.URL.Redacted())
	}
	return h.next.RoundTrip(r)
}
