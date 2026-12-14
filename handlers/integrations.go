package handlers

import (
	"context"
	"html/template"
	"log"
	"net/http"
	"time"

	"github.com/gorilla/mux"

	"github.com/TylerConlee/TicketPulse/integrations"
	"github.com/TylerConlee/TicketPulse/services"
)

// integrationView is one card on the Integrations page.
type integrationView struct {
	ID           string
	Name         string
	Required     bool
	Configured   bool
	Capabilities []string
	Writes       []string
	Calls        *integrations.CallStatus
	LastTest     *integrations.TestResult
	SettingsURL  string
	GuideURL     string
	// Live describes a standing connection, such as Slack's Socket Mode.
	Live    string
	LiveOK  bool
	HasLive bool
}

// Status summarizes the card: not connected, error, connected, or waiting
// for the first call.
func (v *integrationView) Status() string {
	switch {
	case !v.Configured:
		return "not_configured"
	case v.Calls.Calls == 0 && v.LastTest == nil:
		return "waiting"
	case v.LastTest != nil && !v.LastTest.OK && v.LastTest.At.After(v.Calls.LastSuccess):
		return "error"
	case !v.Calls.Healthy():
		return "error"
	}
	return "ok"
}

// IntegrationsHandler lists every integration with its connection status.
func (h *AppHandler) IntegrationsHandler(w http.ResponseWriter, r *http.Request, slackService *services.SlackService) {
	data, err := h.getCommonData(r, "Integrations")
	if err != nil {
		http.Error(w, "Unable to retrieve common data", http.StatusInternalServerError)
		return
	}
	reg := integrations.Default
	var views []*integrationView
	for _, in := range reg.List() {
		v := &integrationView{
			ID: in.ID(), Name: in.Name(), Required: in.Required(), Configured: in.Configured(),
			Writes: in.Writes(), Calls: reg.Calls(in.ID()), LastTest: reg.LastTest(in.ID()),
			SettingsURL: in.SettingsURL(), GuideURL: in.GuideURL(),
		}
		for _, c := range in.Capabilities() {
			v.Capabilities = append(v.Capabilities, c.Describe())
		}
		if in.ID() == services.SlackIntegrationID && slackService != nil {
			ok, msg, at := slackService.SocketState()
			v.HasLive, v.LiveOK = true, ok
			switch {
			case ok:
				v.Live = "Connected " + humanAgo(at)
			case msg != "":
				v.Live = msg
			default:
				v.Live = "Connecting"
			}
		}
		views = append(views, v)
	}
	data["Integrations"] = views

	funcs := template.FuncMap{"ago": humanAgo}
	t, err := template.New("").Funcs(funcs).ParseFiles("templates/layout.html", "templates/admin/integrations.html")
	if err != nil {
		log.Printf("Error parsing integrations template: %v", err)
		http.Error(w, "Unable to render template", http.StatusInternalServerError)
		return
	}
	if err := t.ExecuteTemplate(w, "layout.html", data); err != nil {
		log.Printf("Error rendering integrations template: %v", err)
	}
}

// TestIntegrationHandler runs an integration's live connection test.
func (h *AppHandler) TestIntegrationHandler(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	if _, ok := integrations.Default.Get(id); !ok {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if _, err := integrations.Default.RunTest(ctx, id); err != nil {
		log.Printf("Integration test %s: %v", id, err)
	}
	http.Redirect(w, r, "/admin/integrations#"+id, http.StatusSeeOther)
}
