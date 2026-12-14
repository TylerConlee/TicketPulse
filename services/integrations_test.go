package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/TylerConlee/TicketPulse/integrations"
)

func fakeZendeskForIntegration(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var body any
		switch r.URL.Path {
		case "/oauth/tokens":
			body = map[string]any{"access_token": "tok", "token_type": "bearer", "expires_in": 3600}
		case "/api/v2/users/me.json":
			body = map[string]any{"user": map[string]any{"id": 7, "name": "TicketPulse Bot", "email": "bot@acme.test", "role": "admin"}}
		case "/api/v2/ticket_fields.json":
			body = map[string]any{"ticket_fields": []map[string]any{
				{"id": 360001, "title": "Customer Sentiment", "type": "tagger", "active": true, "removable": true,
					"custom_field_options": []map[string]string{{"name": "Happy", "value": "happy"}}},
				{"id": 1, "title": "Status", "type": "status", "active": true, "removable": false},
			}}
		case "/api/v2/organization_fields.json":
			body = map[string]any{"organization_fields": []map[string]any{{"key": "renewal_date", "title": "Renewal date", "type": "date", "active": true}}}
		case "/api/v2/user_fields.json":
			body = map[string]any{"user_fields": []map[string]any{{"key": "plan", "title": "Plan", "type": "dropdown", "active": false}}}
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ZENDESK_BASE_URL", srv.URL)
}

func TestZendeskIntegration(t *testing.T) {
	fakeZendeskForIntegration(t)
	get := cfgGetter(map[string]string{
		CfgZendeskSubdomain: "acme", CfgZendeskAuthMode: "oauth",
		CfgZendeskOAuthClientID: "tp", CfgZendeskOAuthClientSecret: "secret",
	})
	reg := integrations.NewRegistry()
	RegisterIntegrations(reg, get, func() *SlackService { return nil })

	zd, ok := reg.Get(ZendeskIntegrationID)
	require.True(t, ok)
	assert.True(t, zd.Configured())
	assert.NotEmpty(t, zd.Writes(), "Zendesk writes on Acknowledge, and the page must say so")

	detail, err := zd.Test(context.Background())
	require.NoError(t, err)
	assert.Contains(t, detail, "TicketPulse Bot")
	assert.Contains(t, detail, "OAuth client")

	tickets, err := zd.FieldCatalog(context.Background(), "ticket")
	require.NoError(t, err)
	require.Len(t, tickets, 1, "system fields are left out")
	assert.Equal(t, integrations.FieldDef{Source: "zendesk", Object: "ticket", Key: "360001", Label: "Customer Sentiment",
		Type: "dropdown", Active: true, Options: []integrations.FieldOption{{Label: "Happy", Value: "happy"}}}, tickets[0])

	orgs, err := zd.FieldCatalog(context.Background(), "organization")
	require.NoError(t, err)
	assert.Equal(t, "renewal_date", orgs[0].Key)
	assert.Equal(t, "date", orgs[0].Type)

	users, err := zd.FieldCatalog(context.Background(), "user")
	require.NoError(t, err)
	assert.False(t, users[0].Active)

	_, err = zd.FieldCatalog(context.Background(), "invoice")
	assert.ErrorIs(t, err, integrations.ErrNoFields)

	// Capability lookup finds Zendesk without naming it.
	p, ok := reg.Provider(integrations.AccountsRead)
	require.True(t, ok)
	assert.Equal(t, ZendeskIntegrationID, p.ID())
}

func TestSlackIntegrationNotConfigured(t *testing.T) {
	reg := integrations.NewRegistry()
	RegisterIntegrations(reg, cfgGetter(nil), func() *SlackService { return nil })
	sl, ok := reg.Get(SlackIntegrationID)
	require.True(t, ok)
	assert.False(t, sl.Configured())
	_, err := sl.Test(context.Background())
	assert.ErrorContains(t, err, "both required")
	assert.False(t, reg.Has(integrations.MessagesPost))
}
