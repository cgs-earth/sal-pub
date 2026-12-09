package web

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testIssuer = "https://sal.example/auth/realms/sal"

// bearerApp returns an App whose verifier trusts tokens signed with the
// returned key.
func bearerApp(t *testing.T) (*App, *rsa.PrivateKey) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	keys := &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}
	return &App{verifier: oidc.NewVerifier(testIssuer, keys, &oidc.Config{ClientID: "sal-pub"})}, key
}

// signToken returns an RS256 JWT with claims, plus a valid issuer and expiry
// unless claims sets them.
func signToken(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	all := map[string]any{"iss": testIssuer, "exp": time.Now().Add(time.Hour).Unix()}
	for k, v := range claims {
		all[k] = v
	}
	payload, err := json.Marshal(all)
	require.NoError(t, err)
	enc := base64.RawURLEncoding.EncodeToString
	signed := enc([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc(payload)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	require.NoError(t, err)
	return signed + "." + enc(sig)
}

func bearerRequest(method, token string) *http.Request {
	r := httptest.NewRequest(method, "/users/alice/outbox", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	return r
}

func cliClaims(scope string) map[string]any {
	return map[string]any{"sub": "alice-sub", "aud": "sal-pub", "typ": "Bearer", "scope": scope}
}

func TestBearerWriteScopeAllowsPost(t *testing.T) {
	app, key := bearerApp(t)
	token := signToken(t, key, cliClaims("read write"))
	assert.Equal(t, "alice-sub", app.bearerSubject(bearerRequest(http.MethodPost, token)))
}

func TestBearerReadScopeAllowsGet(t *testing.T) {
	app, key := bearerApp(t)
	token := signToken(t, key, cliClaims("read"))
	assert.Equal(t, "alice-sub", app.bearerSubject(bearerRequest(http.MethodGet, token)))
}

func TestBearerReadScopeDoesNotAllowPost(t *testing.T) {
	app, key := bearerApp(t)
	token := signToken(t, key, cliClaims("read"))
	assert.Empty(t, app.bearerSubject(bearerRequest(http.MethodPost, token)))
}

func TestBearerIDTokenIsRejected(t *testing.T) {
	app, key := bearerApp(t)
	claims := cliClaims("read write")
	claims["typ"] = "ID"
	assert.Empty(t, app.bearerSubject(bearerRequest(http.MethodPost, signToken(t, key, claims))))
}

func TestBearerOtherAudienceIsRejected(t *testing.T) {
	app, key := bearerApp(t)
	claims := cliClaims("read write")
	claims["aud"] = "account"
	assert.Empty(t, app.bearerSubject(bearerRequest(http.MethodPost, signToken(t, key, claims))))
}

func TestBearerExpiredTokenIsRejected(t *testing.T) {
	app, key := bearerApp(t)
	claims := cliClaims("read write")
	claims["exp"] = time.Now().Add(-time.Minute).Unix()
	assert.Empty(t, app.bearerSubject(bearerRequest(http.MethodPost, signToken(t, key, claims))))
}

func TestBearerTokenFromOtherKeyIsRejected(t *testing.T) {
	app, _ := bearerApp(t)
	_, other := bearerApp(t)
	assert.Empty(t, app.bearerSubject(bearerRequest(http.MethodPost, signToken(t, other, cliClaims("read write")))))
}

func TestBearerReadScopeAllowsProxyPost(t *testing.T) {
	app, key := bearerApp(t)
	r := httptest.NewRequest(http.MethodPost, "/proxy", nil)
	r.Header.Set("Authorization", "Bearer "+signToken(t, key, cliClaims("read")))
	assert.Equal(t, "alice-sub", app.bearerSubject(r), "the proxy only reads")
}
