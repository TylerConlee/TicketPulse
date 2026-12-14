package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/slack-go/slack"

	"github.com/TylerConlee/TicketPulse/integrations"
)

// Integration IDs.
const (
	ZendeskIntegrationID = "zendesk"
	SlackIntegrationID   = "slack"
)

// DocsBaseURL is the published documentation site.
const DocsBaseURL = "https://tylerconlee.github.io/TicketPulse/"

// RegisterIntegrations adds Zendesk and Slack to the registry. slack returns
// the running Slack service, or nil before it has started.
func RegisterIntegrations(reg *integrations.Registry, get func(string) (string, error), slackSvc func() *SlackService) {
	reg.Register(&zendeskIntegration{get: get})
	reg.Register(&slackIntegration{get: get, svc: slackSvc})
}

// --- Zendesk ---

type zendeskIntegration struct {
	get func(string) (string, error)
}

func (z *zendeskIntegration) ID() string              { return ZendeskIntegrationID }
func (z *zendeskIntegration) Name() string            { return "Zendesk" }
func (z *zendeskIntegration) Kind() integrations.Kind { return integrations.KindHelpdesk }
func (z *zendeskIntegration) Required() bool          { return true }
func (z *zendeskIntegration) SettingsURL() string     { return "/admin/configuration#zendesk-config" }
func (z *zendeskIntegration) GuideURL() string        { return DocsBaseURL + "setup/zendesk/" }
func (z *zendeskIntegration) FieldObjects() []string {
	return []string{"ticket", "organization", "user"}
}
func (z *zendeskIntegration) settings() *ZendeskSettings { return LoadZendeskSettings(z.get) }

func (z *zendeskIntegration) Configured() bool { return z.settings().Validate() == nil }

func (z *zendeskIntegration) Capabilities() []integrations.Capability {
	return []integrations.Capability{
		integrations.TicketsRead, integrations.TicketsWrite,
		integrations.AccountsRead, integrations.FieldsRead,
	}
}

func (z *zendeskIntegration) Writes() []string {
	return []string{
		"When someone presses Acknowledge on an alert: assigns the ticket to them and adds an internal note.",
	}
}

func (z *zendeskIntegration) Test(ctx context.Context) (string, error) {
	s := z.settings()
	who, err := VerifyZendeskConnection(ctx, s, nil)
	if err != nil {
		return "", err
	}
	how := "OAuth client"
	if s.UsingLegacyToken() {
		how = "legacy API token"
	}
	return fmt.Sprintf("Connected to %s with the %s, acting as %s (%s, %s).", s.Subdomain, how, who.Name, who.Email, who.Role), nil
}

func (z *zendeskIntegration) FieldCatalog(ctx context.Context, object string) ([]integrations.FieldDef, error) {
	zc, err := NewZendeskClientFromSettings(z.settings(), nil, &http.Client{Timeout: 30 * time.Second})
	if err != nil {
		return nil, err
	}
	switch object {
	case "ticket":
		fields, err := zc.ListCustomTicketFields(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]integrations.FieldDef, 0, len(fields))
		for i := range fields {
			f := &fields[i]
			def := integrations.FieldDef{Source: ZendeskIntegrationID, Object: object, Key: strconv.FormatInt(f.ID, 10),
				Label: f.Title, Type: zendeskFieldType(f.Type), Active: true}
			for _, o := range f.Options {
				def.Options = append(def.Options, integrations.FieldOption{Label: o.Name, Value: o.Value})
			}
			out = append(out, def)
		}
		return out, nil
	case "organization":
		fields, err := zc.ListOrganizationFields(ctx)
		if err != nil {
			return nil, err
		}
		return orgFieldDefs(object, fields), nil
	case "user":
		fields, err := zc.ListUserFields(ctx)
		if err != nil {
			return nil, err
		}
		return orgFieldDefs(object, fields), nil
	}
	return nil, integrations.ErrNoFields
}

func orgFieldDefs(object string, fields []OrgField) []integrations.FieldDef {
	out := make([]integrations.FieldDef, 0, len(fields))
	for _, f := range fields {
		out = append(out, integrations.FieldDef{Source: ZendeskIntegrationID, Object: object, Key: f.Key,
			Label: f.Title, Type: zendeskFieldType(f.Type), Active: f.Active})
	}
	return out
}

// zendeskFieldType maps Zendesk's field types onto the shared vocabulary.
func zendeskFieldType(t string) string {
	switch t {
	case "text", "textarea", "regexp", "partialcreditcard":
		return "text"
	case "integer", "decimal", "date", "checkbox", "multiselect", "lookup":
		return t
	case "tagger", "dropdown":
		return "dropdown"
	}
	return t
}

// --- Slack ---

type slackIntegration struct {
	get func(string) (string, error)
	svc func() *SlackService
}

func (s *slackIntegration) ID() string              { return SlackIntegrationID }
func (s *slackIntegration) Name() string            { return "Slack" }
func (s *slackIntegration) Kind() integrations.Kind { return integrations.KindChat }
func (s *slackIntegration) Required() bool          { return true }
func (s *slackIntegration) SettingsURL() string     { return "/admin/configuration#slack-config" }
func (s *slackIntegration) GuideURL() string        { return DocsBaseURL + "setup/slack/" }
func (s *slackIntegration) FieldObjects() []string  { return nil }

func (s *slackIntegration) tokens() (bot, app string) {
	bot, _ = s.get("slack_bot_token")
	app, _ = s.get("slack_app_token")
	return strings.TrimSpace(bot), strings.TrimSpace(app)
}

func (s *slackIntegration) Configured() bool {
	bot, app := s.tokens()
	return bot != "" && app != ""
}

func (s *slackIntegration) Capabilities() []integrations.Capability {
	return []integrations.Capability{
		integrations.MessagesPost, integrations.MessagesDirect,
		integrations.MessagesInteractive, integrations.PeopleLookup,
	}
}

func (s *slackIntegration) Writes() []string {
	return []string{
		"Posts alerts, account alerts and the daily alert log to the channels you choose.",
		"Sends direct messages: daily summaries and account owners' weekly digests.",
	}
}

func (s *slackIntegration) Test(ctx context.Context) (string, error) {
	bot, app := s.tokens()
	if bot == "" || app == "" {
		return "", errors.New("the bot token and app-level token are both required")
	}
	resp, err := slack.New(bot, slack.OptionHTTPClient(slackHTTPClient())).AuthTestContext(ctx)
	if err != nil {
		return "", fmt.Errorf("bot token: %w", err)
	}
	detail := fmt.Sprintf("Connected to the %s workspace as @%s.", resp.Team, resp.User)
	if svc := s.svc(); svc != nil {
		if ok, msg, _ := svc.SocketState(); ok {
			detail += " Live connection for buttons (Socket Mode) is up."
		} else if msg != "" {
			detail += " Live connection for buttons (Socket Mode) is down: " + msg + "."
		}
	}
	return detail, nil
}

func (s *slackIntegration) FieldCatalog(context.Context, string) ([]integrations.FieldDef, error) {
	return nil, integrations.ErrNoFields
}

// slackHTTPClient records every Slack API call for the Integrations page.
func slackHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: integrations.SlackRecordingTransport(integrations.Default, SlackIntegrationID, nil),
	}
}

func (s *SlackService) setSocketState(connected bool, detail string) {
	s.socketMu.Lock()
	defer s.socketMu.Unlock()
	s.socketConnected = connected
	s.socketDetail = detail
	s.socketChangedAt = time.Now()
}

// SocketState reports whether the Socket Mode connection (used for buttons
// such as Acknowledge) is up, the last problem if not, and when it changed.
func (s *SlackService) SocketState() (connected bool, detail string, changed time.Time) {
	s.socketMu.Lock()
	defer s.socketMu.Unlock()
	return s.socketConnected, s.socketDetail, s.socketChangedAt
}
