package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/services"
)

// Sign in with Zendesk uses the OAuth authorization code grant against the same
// Zendesk OAuth client TicketPulse uses for API access. Every company running
// TicketPulse has Zendesk, so this works without a Google Workspace, and each
// login is tied to a real Zendesk agent.
//
// The user's access token is used once, to read /api/v2/users/me, and discarded.

// CfgZendeskLoginAutoProvision lets Zendesk agents who sign in for the first time
// get a TicketPulse account automatically (as regular agents).
const CfgZendeskLoginAutoProvision = "zendesk_login_auto_provision"

// zendeskLoginRedirectURL is the redirect URL to register on the Zendesk OAuth
// client for "Sign in with Zendesk".
func zendeskLoginRedirectURL() string {
	return baseURL + "/auth/zendesk/callback"
}

// GoogleLoginEnabled reports whether Google OAuth credentials are configured.
func GoogleLoginEnabled() bool {
	return os.Getenv("GOOGLE_CLIENT_ID") != "" && os.Getenv("GOOGLE_CLIENT_SECRET") != ""
}

func (h *AppHandler) zendeskLoginSettings() (services.ZendeskSettings, bool) {
	get := func(key string) (string, error) { return models.GetConfiguration(h.DB, key) }
	if h.ConfigCache != nil {
		get = h.ConfigCache.Get
	}
	s := services.LoadZendeskSettings(get)
	return *s, s.Subdomain != "" && s.HasOAuth()
}

// ZendeskLoginEnabled reports whether Sign in with Zendesk can be offered.
func (h *AppHandler) ZendeskLoginEnabled() bool {
	_, ok := h.zendeskLoginSettings()
	return ok
}

// LoginPageHandler renders the sign-in page with the available providers.
func (h *AppHandler) LoginPageHandler(w http.ResponseWriter, r *http.Request) {
	if session, err := store.Get(r, "session-name"); err == nil {
		if _, ok := session.Values["user_id"].(int); ok {
			http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
			return
		}
	}
	s, zdOK := h.zendeskLoginSettings()
	data := map[string]interface{}{
		"GoogleEnabled":  GoogleLoginEnabled(),
		"ZendeskEnabled": zdOK,
		"ZendeskHost":    s.Subdomain + ".zendesk.com",
		"Error":          loginErrorMessage(r.URL.Query().Get("error")),
	}
	t, err := template.ParseFiles("templates/login.html")
	if err != nil {
		log.Println("Error parsing login template:", err)
		http.Error(w, "Error loading login page", http.StatusInternalServerError)
		return
	}
	if err := t.Execute(w, data); err != nil {
		log.Println("Error rendering login template:", err)
	}
}

func loginErrorMessage(code string) string {
	switch code {
	case "":
		return ""
	case "not_agent":
		return "Only Zendesk agents and admins can sign in to TicketPulse."
	case "denied":
		return "Sign-in was cancelled in Zendesk."
	case "unavailable":
		return "Sign in with Zendesk isn't configured yet."
	default:
		return "Sign-in failed. Please try again."
	}
}

// ZendeskLoginHandler starts the authorization code flow.
func (h *AppHandler) ZendeskLoginHandler(w http.ResponseWriter, r *http.Request) {
	s, ok := h.zendeskLoginSettings()
	if !ok {
		http.Redirect(w, r, "/login?error=unavailable", http.StatusSeeOther)
		return
	}
	state := randomState()
	http.SetCookie(w, &http.Cookie{
		Name: "oauthstate", Value: state, MaxAge: 300, HttpOnly: true,
		Secure: IsHTTPS(), SameSite: http.SameSiteLaxMode, Path: "/",
	})
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", s.OAuthClientID)
	q.Set("redirect_uri", zendeskLoginRedirectURL())
	q.Set("scope", "read")
	q.Set("state", state)
	http.Redirect(w, r, s.BaseURL()+"/oauth/authorizations/new?"+q.Encode(), http.StatusTemporaryRedirect)
}

// ZendeskCallbackHandler completes the authorization code flow.
func (h *AppHandler) ZendeskCallbackHandler(w http.ResponseWriter, r *http.Request) {
	if r.FormValue("error") != "" {
		http.Redirect(w, r, "/login?error=denied", http.StatusSeeOther)
		return
	}
	if err := validateOAuthState(r); err != nil {
		log.Println("Zendesk login: invalid OAuth state:", err)
		http.Redirect(w, r, "/login?error=failed", http.StatusSeeOther)
		return
	}
	s, ok := h.zendeskLoginSettings()
	if !ok {
		http.Redirect(w, r, "/login?error=unavailable", http.StatusSeeOther)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	me, err := exchangeZendeskLoginCode(ctx, &s, r.FormValue("code"))
	if err != nil {
		log.Println("Zendesk login: exchange failed:", err)
		http.Redirect(w, r, "/login?error=failed", http.StatusSeeOther)
		return
	}
	if me.Role != "admin" && me.Role != "agent" {
		log.Printf("Zendesk login: rejected role=%q", me.Role)
		http.Redirect(w, r, "/login?error=not_agent", http.StatusSeeOther)
		return
	}

	autoProvision, _ := models.GetConfiguration(h.DB, CfgZendeskLoginAutoProvision)
	user, err := h.findOrProvisionUser(me.Email, me.Name, autoProvision == "true")
	if err != nil {
		if errors.Is(err, ErrUnauthorizedUser) {
			http.Redirect(w, r, "/unauthorized", http.StatusSeeOther)
			return
		}
		log.Println("Zendesk login: user lookup failed:", err)
		http.Redirect(w, r, "/login?error=failed", http.StatusSeeOther)
		return
	}
	if err := createSession(w, r, &user); err != nil {
		log.Println("Zendesk login: session error:", err)
		http.Redirect(w, r, "/login?error=failed", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

type zendeskMe struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Role   string `json:"role"`
	Active bool   `json:"active"`
}

func exchangeZendeskLoginCode(ctx context.Context, s *services.ZendeskSettings, code string) (*zendeskMe, error) {
	if code == "" {
		return nil, errors.New("missing authorization code")
	}
	httpClient := &http.Client{Timeout: 20 * time.Second}
	body, _ := json.Marshal(map[string]string{
		"grant_type":    "authorization_code",
		"code":          code,
		"client_id":     s.OAuthClientID,
		"client_secret": s.OAuthClientSecret,
		"redirect_uri":  zendeskLoginRedirectURL(),
		"scope":         "read",
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.BaseURL()+"/oauth/tokens", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	_ = resp.Body.Close()
	var tok struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	_ = json.Unmarshal(raw, &tok)
	if resp.StatusCode != http.StatusOK || tok.AccessToken == "" {
		return nil, fmt.Errorf("token exchange returned %s (%s)", resp.Status, tok.Error)
	}

	req, _ = http.NewRequestWithContext(ctx, http.MethodGet, s.BaseURL()+"/api/v2/users/me.json", nil)
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	resp, err = httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("users/me returned %s", resp.Status)
	}
	var out struct {
		User zendeskMe `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.User.ID == 0 || out.User.Email == "" {
		return nil, errors.New("zendesk did not return an authenticated user")
	}
	out.User.Email = strings.ToLower(strings.TrimSpace(out.User.Email))
	return &out.User, nil
}

// findOrProvisionUser returns the TicketPulse user for an email. The first user
// ever becomes admin; later unknown users are rejected unless autoProvision is on,
// in which case they are created as agents.
func (h *AppHandler) findOrProvisionUser(email, name string, autoProvision bool) (models.User, error) {
	user, err := models.GetUserByEmail(h.DB, email)
	if err == nil {
		return user, nil
	}
	if !errors.Is(err, models.ErrUserNotFound) {
		return models.User{}, err
	}

	count, err := models.GetUserCount(h.DB)
	if err != nil {
		return models.User{}, err
	}
	role := models.AgentRole
	switch {
	case count == 0:
		role = models.AdminRole
		log.Println("Creating first user as admin:", email)
	case autoProvision:
		log.Println("Auto-provisioning Zendesk agent:", email)
	default:
		return models.User{}, ErrUnauthorizedUser
	}
	if err := models.CreateUser(h.DB, email, name, role, false); err != nil {
		return models.User{}, err
	}
	return models.GetUserByEmail(h.DB, email)
}
