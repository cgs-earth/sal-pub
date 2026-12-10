package activitypub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cgs-earth/sal-pub/internal/httpsig"
	"github.com/cgs-earth/sal-pub/internal/store"
)

func TestPublicAddress(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.215.14":        true,
		"2606:4700::6810:84e5": true,
		"127.0.0.1":            false, // loopback
		"::1":                  false,
		"10.1.2.3":             false, // private: GKE pods and services
		"172.18.0.4":           false, // private: Compose network
		"192.168.1.1":          false,
		"fd00::1":              false,
		"169.254.169.254":      false, // link-local: cloud metadata server
		"fe80::1":              false,
		"100.64.0.1":           false, // carrier-grade NAT
		"0.0.0.0":              false,
		"224.0.0.1":            false, // multicast
		"::ffff:10.0.0.1":      false, // IPv4-mapped private
		"64:ff9b::a00:1":       false, // NAT64 to 10.0.0.1
	} {
		assert.Equal(t, want, publicAddress(netip.MustParseAddr(addr)), addr)
	}
}

func TestFederationClientRefusesHTTP(t *testing.T) {
	_, err := newFederationClient().Get("http://example.org/users/bob")
	assert.ErrorIs(t, err, errBlockedAddress)
}

func TestFederationClientRefusesLoopback(t *testing.T) {
	ts := httptest.NewTLSServer(http.NotFoundHandler())
	defer ts.Close()
	_, err := newFederationClient().Get(ts.URL)
	assert.ErrorIs(t, err, errBlockedAddress)
}

// proxyServer returns a Server and a local actor with a real key, for
// ServeProxy.
func proxyServer(t *testing.T) (*Server, *store.Actor) {
	t.Helper()
	s, err := New(nil, "https://sal.example")
	require.NoError(t, err)
	private, _, err := httpsig.GenerateKey()
	require.NoError(t, err)
	a := testActor()
	a.PrivateKeyPEM = private
	return s, a
}

func proxyRequest(id string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/proxy", strings.NewReader(url.Values{"id": {id}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func TestProxyReturnsRemoteObjectSigned(t *testing.T) {
	var signature string
	remote := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		signature = r.Header.Get("Signature")
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write([]byte(`{"id":"https://r.example/users/bob","type":"Person"}`))
	}))
	defer remote.Close()
	s, a := proxyServer(t)
	s.client = remote.Client() // the guard would refuse the test server's loopback address

	w := httptest.NewRecorder()
	s.ServeProxy(w, proxyRequest(remote.URL+"/users/bob"), a)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.JSONEq(t, `{"id":"https://r.example/users/bob","type":"Person"}`, w.Body.String())
	assert.Equal(t, contentType, w.Header().Get("Content-Type"))
	assert.Contains(t, signature, `keyId="https://sal.example/users/alice#main-key"`)
}

func TestProxyRejectsNonJSON(t *testing.T) {
	remote := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>not an object</html>"))
	}))
	defer remote.Close()
	s, a := proxyServer(t)
	s.client = remote.Client()

	w := httptest.NewRecorder()
	s.ServeProxy(w, proxyRequest(remote.URL+"/page"), a)
	assert.Equal(t, http.StatusBadGateway, w.Code)
}

func TestProxyRefusesPrivateAddress(t *testing.T) {
	remote := httptest.NewTLSServer(http.NotFoundHandler())
	defer remote.Close()
	s, a := proxyServer(t) // with the guarded client

	// A hostname that resolves to a loopback address, like an internal
	// service name inside the cluster.
	u, err := url.Parse(remote.URL)
	require.NoError(t, err)
	host := "localhost:" + u.Port()

	w := httptest.NewRecorder()
	s.ServeProxy(w, proxyRequest("https://"+host+"/internal"), a)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "forbidden: "+host+" is not on a public address\n", w.Body.String(),
		"the address the host resolved to isn't revealed")
}

func TestProxyRejectsHTTP(t *testing.T) {
	s, a := proxyServer(t)
	w := httptest.NewRecorder()
	s.ServeProxy(w, proxyRequest("http://r.example/users/bob"), a)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestProxyRejectsLocalID(t *testing.T) {
	s, a := proxyServer(t)
	w := httptest.NewRecorder()
	s.ServeProxy(w, proxyRequest("https://sal.example/users/alice"), a)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestActorDocumentHasProxyURL(t *testing.T) {
	doc := marshalToMap(t, testActor())
	endpoints, _ := doc["endpoints"].(map[string]any)
	assert.Equal(t, "https://sal.example/proxy", endpoints["proxyUrl"])
}

func TestActorDocumentHasOAuthEndpoints(t *testing.T) {
	s, err := New(nil, "https://sal.example")
	require.NoError(t, err)
	s.OAuthIssuer = "https://sal.example/auth/realms/sal"

	data, err := marshal(s.actorDocument(testActor()))
	require.NoError(t, err)
	var doc struct {
		Endpoints map[string]string `json:"endpoints"`
	}
	require.NoError(t, json.Unmarshal(data, &doc))
	assert.Equal(t, "https://sal.example/auth/realms/sal/protocol/openid-connect/auth", doc.Endpoints["oauthAuthorizationEndpoint"])
	assert.Equal(t, "https://sal.example/auth/realms/sal/protocol/openid-connect/token", doc.Endpoints["oauthTokenEndpoint"])
}

func TestActorDocumentOmitsOAuthEndpointsWithoutIssuer(t *testing.T) {
	doc := marshalToMap(t, testActor())
	endpoints, _ := doc["endpoints"].(map[string]any)
	assert.NotContains(t, endpoints, "oauthAuthorizationEndpoint")
	assert.NotContains(t, endpoints, "oauthTokenEndpoint")
}
