package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetOAuthTokenCache() {
	oauthTokenCacheMu.Lock()
	oauthTokenCache = map[string]*OAuthToken{}
	oauthTokenCacheMu.Unlock()
}

// fakeZendesk is a minimal Zendesk stand-in that issues client-credentials tokens
// and requires a valid bearer token on API calls.
type fakeZendesk struct {
	t            *testing.T
	tokenCalls   int32
	apiCalls     int32
	validToken   atomic.Value // string
	issueCounter int32
	lastAuth     atomic.Value // string
	tokenStatus  int
	tokenBody    string
	expiresIn    int
}

func newFakeZendesk(t *testing.T) (*fakeZendesk, *httptest.Server) {
	f := &fakeZendesk{t: t, tokenStatus: http.StatusOK, expiresIn: 1800}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	t.Setenv("ZENDESK_BASE_URL", srv.URL)
	resetOAuthTokenCache()
	return f, srv
}

func (f *fakeZendesk) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/oauth/tokens" {
		atomic.AddInt32(&f.tokenCalls, 1)
		var body map[string]string
		require.NoError(f.t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(f.t, "client_credentials", body["grant_type"])
		if f.tokenStatus != http.StatusOK {
			w.WriteHeader(f.tokenStatus)
			_, _ = io.WriteString(w, f.tokenBody)
			return
		}
		if body["client_id"] != "tp-client" || body["client_secret"] != "s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"invalid_client","error_description":"Client authentication failed"}`)
			return
		}
		n := atomic.AddInt32(&f.issueCounter, 1)
		tok := fmt.Sprintf("tok-%d", n)
		f.validToken.Store(tok)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"access_token": tok, "token_type": "bearer", "scope": body["scope"], "expires_in": f.expiresIn,
		})
		return
	}

	atomic.AddInt32(&f.apiCalls, 1)
	auth := r.Header.Get("Authorization")
	f.lastAuth.Store(auth)
	valid, _ := f.validToken.Load().(string)
	if auth != "Bearer "+valid || valid == "" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"invalid_token","error_description":"The access token provided is expired, revoked, malformed or invalid"}`)
		return
	}
	switch {
	case r.URL.Path == "/api/v2/users/me.json":
		_, _ = io.WriteString(w, `{"user":{"id":42,"name":"TicketPulse Bot","email":"bot@example.com","role":"admin"}}`)
	case strings.HasPrefix(r.URL.Path, "/api/v2/users/"):
		_, _ = io.WriteString(w, `{"user":{"id":7,"name":"Jane","role":"end-user"}}`)
	case strings.HasPrefix(r.URL.Path, "/api/v2/tickets/") && r.Method == http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		assert.Contains(f.t, string(b), `"public":false`)
		_, _ = io.WriteString(w, `{"ticket":{"id":5}}`)
	default:
		_, _ = io.WriteString(w, `{}`)
	}
}

func oauthSettings() *ZendeskSettings {
	return &ZendeskSettings{
		Subdomain: "acme", Mode: ZendeskAuthModeOAuth,
		OAuthClientID: "tp-client", OAuthClientSecret: "s3cret", OAuthScope: DefaultZendeskOAuthScope,
	}
}

func TestOAuthClient_TokenIsCachedAcrossClients(t *testing.T) {
	f, _ := newFakeZendesk(t)

	for i := 0; i < 3; i++ { // polling builds a new client every cycle
		zc, err := NewZendeskClientFromSettings(oauthSettings(), nil, &http.Client{})
		require.NoError(t, err)
		_, err = zc.GetRequesterByID(int64(100 + i))
		require.NoError(t, err)
	}
	assert.Equal(t, int32(1), atomic.LoadInt32(&f.tokenCalls), "token should be requested once and reused")
	assert.Equal(t, "Bearer tok-1", f.lastAuth.Load())
}

func TestOAuthClient_RefreshesOnInvalidToken(t *testing.T) {
	f, _ := newFakeZendesk(t)
	zc, err := NewZendeskClientFromSettings(oauthSettings(), nil, &http.Client{})
	require.NoError(t, err)

	_, err = zc.GetRequesterByID(1)
	require.NoError(t, err)

	// Zendesk revokes the token (e.g. client secret rotated or TTL reached early).
	f.validToken.Store("something-else")
	// The next issued token becomes valid again.
	_, err = zc.GetRequesterByID(2)
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&f.tokenCalls))
	assert.Equal(t, "Bearer tok-2", f.lastAuth.Load())
}

func TestOAuthClient_RefreshesBeforeExpiry(t *testing.T) {
	f, srv := newFakeZendesk(t)
	f.expiresIn = 60 // shorter than the refresh skew, so every call re-requests
	auth := NewClientCredentialsAuth(srv.URL, "tp-client", "s3cret", "", nil)

	_, err := auth.Token(context.Background())
	require.NoError(t, err)
	_, err = auth.Token(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int32(2), atomic.LoadInt32(&f.tokenCalls))
}

func TestOAuthClient_LibraryCallsCarryBearer(t *testing.T) {
	f, _ := newFakeZendesk(t)
	zc, err := NewZendeskClientFromSettings(oauthSettings(), nil, &http.Client{})
	require.NoError(t, err)

	require.NoError(t, zc.AddInternalNote(5, "acknowledged"))
	assert.Equal(t, "Bearer tok-1", f.lastAuth.Load())
}

func TestOAuthClient_BadCredentials(t *testing.T) {
	newFakeZendesk(t)
	s := oauthSettings()
	s.OAuthClientSecret = "wrong"
	_, err := VerifyZendeskConnection(context.Background(), s, nil)
	require.Error(t, err)
	var oe *OAuthError
	require.ErrorAs(t, err, &oe)
	assert.Equal(t, "invalid_client", oe.Code)
}

func TestVerifyZendeskConnection_ReturnsIdentity(t *testing.T) {
	newFakeZendesk(t)
	id, err := VerifyZendeskConnection(context.Background(), oauthSettings(), nil)
	require.NoError(t, err)
	assert.Equal(t, int64(42), id.ID)
	assert.Equal(t, "TicketPulse Bot", id.Name)
}

func TestNonInvalidToken401IsNotRetried(t *testing.T) {
	var tokenCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/tokens" {
			atomic.AddInt32(&tokenCalls, 1)
			_, _ = io.WriteString(w, `{"access_token":"x","expires_in":1800}`)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"Couldn't authenticate you"}`)
	}))
	defer srv.Close()
	t.Setenv("ZENDESK_BASE_URL", srv.URL)
	resetOAuthTokenCache()

	zc, err := NewZendeskClientFromSettings(oauthSettings(), nil, &http.Client{})
	require.NoError(t, err)
	_, err = zc.GetRequesterByID(1)
	require.Error(t, err)
	assert.Equal(t, int32(1), atomic.LoadInt32(&tokenCalls))
}

func TestLoadZendeskSettings_ModeResolution(t *testing.T) {
	t.Setenv("ZENDESK_SUBDOMAIN", "")
	t.Setenv("ZENDESK_OAUTH_CLIENT_ID", "")
	t.Setenv("ZENDESK_OAUTH_CLIENT_SECRET", "")

	cfg := func(m map[string]string) func(string) (string, error) {
		return func(k string) (string, error) { return m[k], nil }
	}

	legacy := LoadZendeskSettings(cfg(map[string]string{
		CfgZendeskSubdomain: "https://Acme.zendesk.com/", CfgZendeskEmail: "a@b.c", CfgZendeskAPIKey: "k",
	}))
	assert.Equal(t, ZendeskAuthModeAPIToken, legacy.Mode)
	assert.Equal(t, "acme", legacy.Subdomain)
	assert.True(t, legacy.UsingLegacyToken())
	assert.NoError(t, legacy.Validate())

	both := LoadZendeskSettings(cfg(map[string]string{
		CfgZendeskSubdomain: "acme", CfgZendeskEmail: "a@b.c", CfgZendeskAPIKey: "k",
		CfgZendeskOAuthClientID: "id", CfgZendeskOAuthClientSecret: "sec",
	}))
	assert.Equal(t, ZendeskAuthModeOAuth, both.Mode, "OAuth wins when both are configured")
	assert.Equal(t, DefaultZendeskOAuthScope, both.OAuthScope)

	explicit := LoadZendeskSettings(cfg(map[string]string{
		CfgZendeskSubdomain: "acme", CfgZendeskAuthMode: "oauth",
	}))
	assert.Error(t, explicit.Validate(), "explicit OAuth mode without a client must not validate")

	assert.Error(t, LoadZendeskSettings(cfg(map[string]string{})).Validate())
}

func TestLoadZendeskSettings_EnvFallback(t *testing.T) {
	t.Setenv("ZENDESK_SUBDOMAIN", "envco")
	t.Setenv("ZENDESK_OAUTH_CLIENT_ID", "env-id")
	t.Setenv("ZENDESK_OAUTH_CLIENT_SECRET", "env-secret")

	s := LoadZendeskSettings(func(string) (string, error) { return "", nil })
	assert.Equal(t, "envco", s.Subdomain)
	assert.Equal(t, ZendeskAuthModeOAuth, s.Mode)
	assert.NoError(t, s.Validate())

	// Database values take precedence over the environment.
	s = LoadZendeskSettings(func(k string) (string, error) {
		if k == CfgZendeskSubdomain {
			return "dbco", nil
		}
		return "", nil
	})
	assert.Equal(t, "dbco", s.Subdomain)
}

func TestAPITokenAuthStillWorks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		require.True(t, ok)
		assert.Equal(t, "agent@example.com/token", u)
		assert.Equal(t, "legacy", p)
		_, _ = io.WriteString(w, `{"user":{"id":9,"name":"Agent","role":"agent"}}`)
	}))
	defer srv.Close()
	t.Setenv("ZENDESK_BASE_URL", srv.URL)

	zc, err := NewZendeskClientFromSettings(&ZendeskSettings{
		Subdomain: "acme", Mode: ZendeskAuthModeAPIToken, Email: "agent@example.com", APIToken: "legacy",
	}, nil, &http.Client{Timeout: 5 * time.Second})
	require.NoError(t, err)
	u, err := zc.GetRequesterByID(9)
	require.NoError(t, err)
	assert.Equal(t, "Agent", u.Name)
}
