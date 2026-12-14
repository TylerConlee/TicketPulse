package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TylerConlee/TicketPulse/integrations"
	"github.com/TylerConlee/TicketPulse/logging"
)

// Zendesk authentication modes.
//
// Zendesk is retiring API tokens: existing accounts could no longer create them
// after 2026-10-27 and every remaining token is permanently deactivated on
// 2027-04-30. OAuth (client credentials grant) is the supported path forward;
// API-token auth is kept only as a legacy fallback during the transition.
const (
	ZendeskAuthModeOAuth    = "oauth"
	ZendeskAuthModeAPIToken = "api_token"

	DefaultZendeskOAuthScope = "read write"
)

// ZendeskAPITokenSunset is when Zendesk permanently deactivates all API tokens.
var ZendeskAPITokenSunset = time.Date(2027, time.April, 30, 0, 0, 0, 0, time.UTC)

// Configuration keys for Zendesk connection settings.
const (
	CfgZendeskSubdomain         = "zendesk_subdomain"
	CfgZendeskAuthMode          = "zendesk_auth_mode"
	CfgZendeskOAuthClientID     = "zendesk_oauth_client_id"
	CfgZendeskOAuthClientSecret = "zendesk_oauth_client_secret"
	CfgZendeskOAuthScope        = "zendesk_oauth_scope"
	CfgZendeskEmail             = "zendesk_email"   // legacy API-token auth only
	CfgZendeskAPIKey            = "zendesk_api_key" // legacy API-token auth only
)

// zendeskEnvOverrides maps configuration keys to environment variables. When the
// database has no value for a key, the environment variable is used. This lets a
// deployment bootstrap its Zendesk connection (and "Sign in with Zendesk") without
// first logging in to the web UI.
var zendeskEnvOverrides = map[string]string{
	CfgZendeskSubdomain:         "ZENDESK_SUBDOMAIN",
	CfgZendeskOAuthClientID:     "ZENDESK_OAUTH_CLIENT_ID",
	CfgZendeskOAuthClientSecret: "ZENDESK_OAUTH_CLIENT_SECRET",
	CfgZendeskOAuthScope:        "ZENDESK_OAUTH_SCOPE",
}

// ZendeskSettings is the resolved Zendesk connection configuration.
type ZendeskSettings struct {
	Subdomain         string
	Mode              string
	OAuthClientID     string
	OAuthClientSecret string
	OAuthScope        string
	Email             string // legacy
	APIToken          string // legacy
}

// BaseURL returns the Zendesk API origin for the account.
func (s *ZendeskSettings) BaseURL() string {
	return zendeskBaseURL(s.Subdomain)
}

func zendeskBaseURL(subdomain string) string {
	if override := os.Getenv("ZENDESK_BASE_URL"); override != "" {
		return strings.TrimRight(override, "/")
	}
	return "https://" + subdomain + ".zendesk.com"
}

// HasOAuth reports whether OAuth client credentials are configured.
func (s *ZendeskSettings) HasOAuth() bool {
	return s.OAuthClientID != "" && s.OAuthClientSecret != ""
}

// HasAPIToken reports whether legacy API-token credentials are configured.
func (s *ZendeskSettings) HasAPIToken() bool {
	return s.Email != "" && s.APIToken != ""
}

// Validate checks that the settings are complete for the selected mode.
func (s *ZendeskSettings) Validate() error {
	if s.Subdomain == "" {
		return errors.New("zendesk subdomain is not configured")
	}
	switch s.Mode {
	case ZendeskAuthModeOAuth:
		if !s.HasOAuth() {
			return errors.New("zendesk OAuth client ID and secret are not configured")
		}
	case ZendeskAuthModeAPIToken:
		if !s.HasAPIToken() {
			return errors.New("zendesk email and API token are not configured")
		}
	default:
		return errors.New("zendesk credentials are not configured")
	}
	return nil
}

// UsingLegacyToken reports whether the connection still relies on API tokens.
func (s *ZendeskSettings) UsingLegacyToken() bool {
	return s.Mode == ZendeskAuthModeAPIToken
}

// Authenticator builds the request authenticator for these settings.
func (s *ZendeskSettings) Authenticator(httpClient *http.Client) ZendeskAuthenticator {
	if s.Mode == ZendeskAuthModeAPIToken {
		return &APITokenAuth{Email: s.Email, Token: s.APIToken}
	}
	return NewClientCredentialsAuth(s.BaseURL(), s.OAuthClientID, s.OAuthClientSecret, s.OAuthScope, httpClient)
}

// LoadZendeskSettings resolves Zendesk settings from a key lookup function
// (database or config cache), falling back to environment variables.
//
// Mode resolution: an explicit zendesk_auth_mode wins; otherwise OAuth is used when
// a client ID and secret exist, and the legacy API token when only it exists.
func LoadZendeskSettings(get func(string) (string, error)) *ZendeskSettings {
	read := func(key string) string {
		v, err := get(key)
		if err == nil && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		if env, ok := zendeskEnvOverrides[key]; ok {
			return strings.TrimSpace(os.Getenv(env))
		}
		return ""
	}

	s := ZendeskSettings{
		Subdomain:         normalizeSubdomain(read(CfgZendeskSubdomain)),
		OAuthClientID:     read(CfgZendeskOAuthClientID),
		OAuthClientSecret: read(CfgZendeskOAuthClientSecret),
		OAuthScope:        read(CfgZendeskOAuthScope),
		Email:             read(CfgZendeskEmail),
		APIToken:          read(CfgZendeskAPIKey),
	}
	if s.OAuthScope == "" {
		s.OAuthScope = DefaultZendeskOAuthScope
	}

	switch read(CfgZendeskAuthMode) {
	case ZendeskAuthModeOAuth:
		s.Mode = ZendeskAuthModeOAuth
	case ZendeskAuthModeAPIToken:
		s.Mode = ZendeskAuthModeAPIToken
	default:
		switch {
		case s.HasOAuth():
			s.Mode = ZendeskAuthModeOAuth
		case s.HasAPIToken():
			s.Mode = ZendeskAuthModeAPIToken
		}
	}
	return &s
}

// normalizeSubdomain accepts "acme", "acme.zendesk.com" or "https://acme.zendesk.com/".
func normalizeSubdomain(v string) string {
	v = strings.TrimSpace(strings.ToLower(v))
	v = strings.TrimPrefix(v, "https://")
	v = strings.TrimPrefix(v, "http://")
	v = strings.TrimSuffix(v, "/")
	v = strings.TrimSuffix(v, ".zendesk.com")
	return v
}

// NormalizeZendeskSubdomain is exported for handlers that accept user input.
func NormalizeZendeskSubdomain(v string) string { return normalizeSubdomain(v) }

// ZendeskAuthenticator applies credentials to outgoing Zendesk API requests.
type ZendeskAuthenticator interface {
	// Apply sets the Authorization header on req.
	Apply(ctx context.Context, req *http.Request) error
	// Invalidate discards any cached token so the next Apply fetches a new one.
	Invalidate()
	// Mode returns ZendeskAuthModeOAuth or ZendeskAuthModeAPIToken.
	Mode() string
}

// APITokenAuth is the legacy email/token basic-auth scheme.
type APITokenAuth struct {
	Email string
	Token string
}

func (a *APITokenAuth) Apply(_ context.Context, req *http.Request) error {
	req.SetBasicAuth(a.Email+"/token", a.Token)
	return nil
}
func (a *APITokenAuth) Invalidate()  {}
func (a *APITokenAuth) Mode() string { return ZendeskAuthModeAPIToken }

// OAuthToken is a cached access token.
type OAuthToken struct {
	AccessToken string
	Scope       string
	ExpiresAt   time.Time
}

// tokenRefreshSkew renews tokens slightly before they expire.
const tokenRefreshSkew = 2 * time.Minute

// defaultTokenLifetime is assumed when Zendesk does not report expires_in
// (legacy OAuth clients can issue non-expiring tokens). Re-requesting hourly keeps
// behavior predictable either way.
const defaultTokenLifetime = time.Hour

// process-wide token cache: polling builds a fresh ZendeskClient every cycle, and
// requesting a new token on each cycle would be wasteful.
var (
	oauthTokenCacheMu sync.Mutex
	oauthTokenCache   = map[string]*OAuthToken{}
)

// ClientCredentialsAuth implements the OAuth client credentials grant.
//
// Zendesk attributes everything done with these tokens (internal notes, ticket
// updates, audit log entries) to the Zendesk user who created the OAuth client, so
// deployments should create the client from a dedicated service account.
type ClientCredentialsAuth struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
	Scope        string
	HTTPClient   *http.Client
	Now          func() time.Time

	fetchMu sync.Mutex
}

// NewClientCredentialsAuth constructs a client credentials authenticator.
func NewClientCredentialsAuth(baseURL, clientID, clientSecret, scope string, httpClient *http.Client) *ClientCredentialsAuth {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	if scope == "" {
		scope = DefaultZendeskOAuthScope
	}
	return &ClientCredentialsAuth{
		BaseURL:      strings.TrimRight(baseURL, "/"),
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Scope:        scope,
		HTTPClient:   httpClient,
		Now:          time.Now,
	}
}

func (a *ClientCredentialsAuth) Mode() string { return ZendeskAuthModeOAuth }

func (a *ClientCredentialsAuth) cacheKey() string {
	h := sha256.Sum256([]byte(a.BaseURL + "\x00" + a.ClientID + "\x00" + a.ClientSecret + "\x00" + a.Scope))
	return hex.EncodeToString(h[:])
}

func (a *ClientCredentialsAuth) cached() *OAuthToken {
	oauthTokenCacheMu.Lock()
	defer oauthTokenCacheMu.Unlock()
	tok := oauthTokenCache[a.cacheKey()]
	if tok == nil || a.Now().Add(tokenRefreshSkew).After(tok.ExpiresAt) {
		return nil
	}
	return tok
}

// Token returns a valid access token, requesting a new one when needed.
func (a *ClientCredentialsAuth) Token(ctx context.Context) (*OAuthToken, error) {
	if tok := a.cached(); tok != nil {
		return tok, nil
	}
	a.fetchMu.Lock()
	defer a.fetchMu.Unlock()
	if tok := a.cached(); tok != nil {
		return tok, nil
	}
	tok, err := a.requestToken(ctx)
	Health.RecordToken(tok, err)
	if err != nil {
		return nil, err
	}
	oauthTokenCacheMu.Lock()
	oauthTokenCache[a.cacheKey()] = tok
	oauthTokenCacheMu.Unlock()
	return tok, nil
}

// Invalidate drops the cached token (e.g. after a 401 invalid_token).
func (a *ClientCredentialsAuth) Invalidate() {
	oauthTokenCacheMu.Lock()
	delete(oauthTokenCache, a.cacheKey())
	oauthTokenCacheMu.Unlock()
}

func (a *ClientCredentialsAuth) Apply(ctx context.Context, req *http.Request) error {
	tok, err := a.Token(ctx)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	return nil
}

// OAuthError describes a failed token request.
type OAuthError struct {
	Status      int
	Code        string
	Description string
}

func (e *OAuthError) Error() string {
	msg := fmt.Sprintf("zendesk OAuth token request failed (HTTP %d)", e.Status)
	if e.Code != "" {
		msg += ": " + e.Code
	}
	if e.Description != "" {
		msg += " - " + e.Description
	}
	return msg
}

func (a *ClientCredentialsAuth) requestToken(ctx context.Context) (*OAuthToken, error) {
	body, _ := json.Marshal(map[string]string{
		"grant_type":    "client_credentials",
		"client_id":     a.ClientID,
		"client_secret": a.ClientSecret,
		"scope":         a.Scope,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.BaseURL+"/oauth/tokens", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := a.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("zendesk OAuth token request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))

	var parsed struct {
		AccessToken      string `json:"access_token"`
		Scope            string `json:"scope"`
		ExpiresIn        int64  `json:"expires_in"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	_ = json.Unmarshal(raw, &parsed)

	if resp.StatusCode != http.StatusOK || parsed.AccessToken == "" {
		return nil, &OAuthError{Status: resp.StatusCode, Code: parsed.Error, Description: parsed.ErrorDescription}
	}

	lifetime := defaultTokenLifetime
	if parsed.ExpiresIn > 0 {
		lifetime = time.Duration(parsed.ExpiresIn) * time.Second
	}
	logging.Debug(logging.AreaZendesk, "OAuth: obtained client-credentials token (scope=%q, lifetime=%s)", parsed.Scope, lifetime)
	return &OAuthToken{AccessToken: parsed.AccessToken, Scope: parsed.Scope, ExpiresAt: a.Now().Add(lifetime)}, nil
}

// zendeskAuthTransport injects credentials into every request and, for OAuth,
// retries once with a fresh token when Zendesk reports invalid_token. Using a
// transport means both the go-zendesk library and hand-built requests share one
// auth path.
type zendeskAuthTransport struct {
	base http.RoundTripper
	auth ZendeskAuthenticator
}

func newZendeskHTTPClient(base *http.Client, auth ZendeskAuthenticator) *http.Client {
	if base == nil {
		base = &http.Client{}
	}
	rt := base.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	timeout := base.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	// Outermost: record each request's final outcome (after any token
	// refresh) for the Integrations page.
	transport := integrations.RecordingTransport(integrations.Default, ZendeskIntegrationID, &zendeskAuthTransport{base: rt, auth: auth})
	return &http.Client{Transport: transport, Timeout: timeout}
}

// maxRateLimitRetries is how many times a request rate-limited by Zendesk
// (HTTP 429) is retried after waiting for its Retry-After.
const maxRateLimitRetries = 3

// maxRetryAfter caps a single wait so a misbehaving header can't stall polling.
const maxRetryAfter = 60 * time.Second

// rateLimitSleep waits for d or until ctx ends; tests replace it.
var rateLimitSleep = func(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// retryAfter reads Retry-After (seconds), defaulting to 10s.
func retryAfter(resp *http.Response) time.Duration {
	if secs, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && secs >= 0 {
		d := time.Duration(secs) * time.Second
		if d > maxRetryAfter {
			d = maxRetryAfter
		}
		return d
	}
	return 10 * time.Second
}

// RoundTrip retries requests Zendesk rate-limits (429) after the Retry-After
// it asks for. A 429 means Zendesk did not process the request, so any method
// is safe to resend.
func (t *zendeskAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		attemptReq := req
		if attempt > 0 {
			attemptReq = req.Clone(req.Context())
			if req.Body != nil {
				if req.GetBody == nil {
					return nil, errors.New("zendesk rate limit: cannot resend request body")
				}
				b, err := req.GetBody()
				if err != nil {
					return nil, err
				}
				attemptReq.Body = b
			}
		}
		resp, err := t.roundTripAuthed(attemptReq)
		if err != nil || resp.StatusCode != http.StatusTooManyRequests || attempt == maxRateLimitRetries {
			return resp, err
		}
		wait := retryAfter(resp)
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		logging.Debug(logging.AreaZendesk, "Zendesk rate limit on %s %s; retrying in %s (attempt %d)", req.Method, req.URL.Path, wait, attempt+1)
		if err := rateLimitSleep(req.Context(), wait); err != nil {
			return nil, err
		}
	}
}

func (t *zendeskAuthTransport) roundTripAuthed(req *http.Request) (*http.Response, error) {
	first := req.Clone(req.Context())
	if err := t.auth.Apply(req.Context(), first); err != nil {
		return nil, err
	}
	resp, err := t.base.RoundTrip(first)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || t.auth.Mode() != ZendeskAuthModeOAuth {
		return resp, err
	}

	// Only a 401 whose body says invalid_token is fixed by a new token.
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if !bytes.Contains(raw, []byte("invalid_token")) || (req.Body != nil && req.GetBody == nil) {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		return resp, nil
	}

	logging.Debug(logging.AreaZendesk, "OAuth: access token rejected, requesting a new one")
	t.auth.Invalidate()
	retry := req.Clone(req.Context())
	if req.GetBody != nil {
		b, gerr := req.GetBody()
		if gerr != nil {
			return nil, gerr
		}
		retry.Body = b
	}
	if err := t.auth.Apply(req.Context(), retry); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(retry)
}

// ZendeskIdentity is the Zendesk user an authenticator acts as.
type ZendeskIdentity struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

// VerifyZendeskConnection authenticates with the given settings and returns the
// Zendesk user that API actions will be attributed to.
func VerifyZendeskConnection(ctx context.Context, s *ZendeskSettings, base *http.Client) (*ZendeskIdentity, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if base == nil {
		base = &http.Client{Timeout: 20 * time.Second}
	}
	auth := s.Authenticator(base)
	auth.Invalidate() // always prove the credentials, never trust a cached token
	client := newZendeskHTTPClient(base, auth)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.BaseURL()+"/api/v2/users/me.json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("zendesk returned %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	var out struct {
		User ZendeskIdentity `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("failed to parse Zendesk response: %w", err)
	}
	// An unauthenticated call to /users/me returns an anonymous user with id 0.
	if out.User.ID == 0 {
		return nil, errors.New("zendesk accepted the request but did not authenticate it; check the credentials")
	}
	return &out.User, nil
}
