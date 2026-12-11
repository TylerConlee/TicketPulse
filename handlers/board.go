package handlers

import (
	"net/http"
	"strings"
	"time"

	"github.com/TylerConlee/TicketPulse/services"
)

type boardTier struct {
	Label   string `json:"label"`
	Seconds int64  `json:"seconds"`
	Color   string `json:"color"`
}

func boardTiers() []boardTier {
	th := services.ActiveSLAThresholds()
	tiers := make([]boardTier, 0, len(th.Tiers))
	for i := len(th.Tiers) - 1; i >= 0; i-- { // tightest first
		t := th.Tiers[i]
		tiers = append(tiers, boardTier{Label: strings.TrimSuffix(t.Label, " remaining"), Seconds: int64(t.Within.Seconds()), Color: t.Color})
	}
	return tiers
}

// BoardPageHandler renders the live SLA board shell; data loads from BoardDataHandler.
func (h *AppHandler) BoardPageHandler(w http.ResponseWriter, r *http.Request) {
	data, err := h.getCommonData(r, "Live SLA Board")
	if err != nil {
		http.Error(w, "Unable to retrieve common data", http.StatusInternalServerError)
		return
	}
	data["Subdomain"] = services.LoadZendeskSettings(h.configGetter()).Subdomain
	h.renderTemplate(w, "templates/board.html", data)
}

// BoardDataHandler returns the latest board snapshot as JSON.
func (h *AppHandler) BoardDataHandler(w http.ResponseWriter, r *http.Request) {
	snap := services.Board.Get()
	me := strings.ToLower(h.getCurrentUser(r).Email)
	for i := range snap.Tickets {
		snap.Tickets[i].Mine = me != "" && strings.ToLower(snap.Tickets[i].AssigneeEmail) == me
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"updated_at": snap.UpdatedAt,
		"server_now": time.Now(),
		"tickets":    nonNilTickets(snap.Tickets),
		"tiers":      boardTiers(),
		"poll":       pollStatus(services.Health.Snapshot()),
	})
}

func nonNilTickets(t []services.BoardTicket) []services.BoardTicket {
	if t == nil {
		return []services.BoardTicket{}
	}
	return t
}
