package handlers

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/services"
	"github.com/TylerConlee/TicketPulse/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeZendeskLogin answers the authorization-code token exchange and users/me.
func fakeZendeskLogin(t *testing.T, role, email string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/tokens":
			var body map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "authorization_code", body["grant_type"])
			assert.Equal(t, "good-code", body["code"])
			assert.Equal(t, "tp-client", body["client_id"])
			assert.Equal(t, "s3cret", body["client_secret"])
			assert.True(t, strings.HasSuffix(body["redirect_uri"], "/auth/zendesk/callback"))
			_, _ = io.WriteString(w, `{"access_token":"user-token","token_type":"bearer"}`)
		case "/api/v2/users/me.json":
			assert.Equal(t, "Bearer user-token", r.Header.Get("Authorization"))
			_, _ = io.WriteString(w, `{"user":{"id":11,"name":"Pat Agent","email":"`+email+`","role":"`+role+`","active":true}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ZENDESK_BASE_URL", srv.URL)
	return srv
}

func setupZendeskLoginHandler(t *testing.T) *AppHandler {
	t.Helper()
	models.InitEncryption([]byte("0123456789abcdef0123456789abcdef"))
	InitAuth([]byte("0123456789abcdef0123456789abcdef"), []byte("csrf-key-0123456789abcdef012345"), "http://localhost:8080")
	database := testutil.SetupTestDB()
	t.Cleanup(func() { _ = database.Close() })
	require.NoError(t, models.SetConfiguration(database, services.CfgZendeskSubdomain, "acme"))
	require.NoError(t, models.SetConfiguration(database, services.CfgZendeskOAuthClientID, "tp-client"))
	require.NoError(t, models.SetConfiguration(database, services.CfgZendeskOAuthClientSecret, "s3cret"))
	return NewAppHandler(database, nil, nil)
}

func callback(t *testing.T, h *AppHandler, code string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/auth/zendesk/callback?code="+code+"&state=abc", nil)
	req.AddCookie(&http.Cookie{Name: "oauthstate", Value: "abc"})
	rec := httptest.NewRecorder()
	h.ZendeskCallbackHandler(rec, req)
	return rec
}

func TestZendeskLogin_RedirectsToZendesk(t *testing.T) {
	srv := fakeZendeskLogin(t, "agent", "pat@example.com")
	h := setupZendeskLoginHandler(t)

	rec := httptest.NewRecorder()
	h.ZendeskLoginHandler(rec, httptest.NewRequest("GET", "/auth/zendesk/login", nil))
	require.Equal(t, http.StatusTemporaryRedirect, rec.Code)

	loc, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(loc.String(), srv.URL+"/oauth/authorizations/new"))
	assert.Equal(t, "code", loc.Query().Get("response_type"))
	assert.Equal(t, "tp-client", loc.Query().Get("client_id"))
	assert.Equal(t, "http://localhost:8080/auth/zendesk/callback", loc.Query().Get("redirect_uri"))
	assert.NotEmpty(t, loc.Query().Get("state"))
}

func TestZendeskLogin_FirstUserBecomesAdmin(t *testing.T) {
	fakeZendeskLogin(t, "admin", "Pat@Example.com")
	h := setupZendeskLoginHandler(t)

	rec := callback(t, h, "good-code")
	assert.Equal(t, "/dashboard", rec.Header().Get("Location"))
	u, err := models.GetUserByEmail(h.DB, "pat@example.com")
	require.NoError(t, err)
	assert.Equal(t, models.AdminRole, u.Role)
}

func TestZendeskLogin_EndUserRejected(t *testing.T) {
	fakeZendeskLogin(t, "end-user", "customer@example.com")
	h := setupZendeskLoginHandler(t)

	rec := callback(t, h, "good-code")
	assert.Equal(t, "/login?error=not_agent", rec.Header().Get("Location"))
}

func TestZendeskLogin_UnknownAgentNeedsAutoProvision(t *testing.T) {
	fakeZendeskLogin(t, "agent", "new@example.com")
	h := setupZendeskLoginHandler(t)
	require.NoError(t, models.CreateUser(h.DB, "owner@example.com", "Owner", models.AdminRole, false))

	rec := callback(t, h, "good-code")
	assert.Equal(t, "/unauthorized", rec.Header().Get("Location"))

	require.NoError(t, models.SetConfiguration(h.DB, CfgZendeskLoginAutoProvision, "true"))
	rec = callback(t, h, "good-code")
	assert.Equal(t, "/dashboard", rec.Header().Get("Location"))
	u, err := models.GetUserByEmail(h.DB, "new@example.com")
	require.NoError(t, err)
	assert.Equal(t, models.AgentRole, u.Role)
}

func TestZendeskLogin_StateMismatch(t *testing.T) {
	fakeZendeskLogin(t, "agent", "pat@example.com")
	h := setupZendeskLoginHandler(t)
	req := httptest.NewRequest("GET", "/auth/zendesk/callback?code=good-code&state=evil", nil)
	req.AddCookie(&http.Cookie{Name: "oauthstate", Value: "abc"})
	rec := httptest.NewRecorder()
	h.ZendeskCallbackHandler(rec, req)
	assert.Equal(t, "/login?error=failed", rec.Header().Get("Location"))
}

func TestZendeskLogin_UnavailableWithoutClient(t *testing.T) {
	t.Setenv("ZENDESK_OAUTH_CLIENT_ID", "")
	t.Setenv("ZENDESK_OAUTH_CLIENT_SECRET", "")
	models.InitEncryption([]byte("0123456789abcdef0123456789abcdef"))
	InitAuth([]byte("0123456789abcdef0123456789abcdef"), []byte("csrf-key-0123456789abcdef012345"), "http://localhost:8080")
	database := testutil.SetupTestDB()
	defer func() { _ = database.Close() }()
	h := NewAppHandler(database, nil, nil)
	assert.False(t, h.ZendeskLoginEnabled())

	rec := httptest.NewRecorder()
	h.ZendeskLoginHandler(rec, httptest.NewRequest("GET", "/auth/zendesk/login", nil))
	assert.Equal(t, "/login?error=unavailable", rec.Header().Get("Location"))
}
