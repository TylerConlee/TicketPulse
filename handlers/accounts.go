package handlers

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/services"
	"github.com/gorilla/mux"
)

func (h *AppHandler) configGetter() func(string) (string, error) {
	if h.ConfigCache != nil {
		return h.ConfigCache.Get
	}
	return func(key string) (string, error) { return models.GetConfiguration(h.DB, key) }
}

// accountView is an account row prepared for templates.
type accountView struct {
	services.ScoredAccount
	OwnerName string
}

func toAccountViews(list []services.ScoredAccount) []accountView {
	out := make([]accountView, 0, len(list))
	for i := range list {
		a := &list[i]
		v := accountView{ScoredAccount: *a}
		switch {
		case a.Owner != nil:
			v.OwnerName = a.Owner.Name
		case a.OwnerRef != "":
			v.OwnerName = a.OwnerRef
		}
		out = append(out, v)
	}
	return out
}

// AccountsHandler lists accounts with health, renewal and ownership.
func (h *AppHandler) AccountsHandler(w http.ResponseWriter, r *http.Request, cs *services.CSService) {
	data, err := h.getCommonData(r, "Accounts")
	if err != nil {
		http.Error(w, "Unable to retrieve common data", http.StatusInternalServerError)
		return
	}
	cfg := services.LoadCustomerSuccessSettings(h.configGetter())
	data["CSEnabled"] = cfg.Enabled
	data["Settings"] = cfg
	if cs != nil {
		data["Sync"] = cs.LastResult()
	}

	scored, err := services.BuildScoredAccounts(r.Context(), h.DB, cfg, time.Now())
	if err != nil {
		log.Println("Accounts: scoring failed:", err)
		http.Error(w, "Unable to load accounts", http.StatusInternalServerError)
		return
	}

	q := r.URL.Query()
	view := q.Get("view")
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))
	user := h.getCurrentUser(r)

	var filtered []services.ScoredAccount
	counts := map[string]int{}
	for i := range scored {
		a := &scored[i]
		active := a.Activity.TotalTickets > 0 || a.Watched || a.Health.InRenewal || a.ContractValue > 0
		if !active && view != "all" {
			continue
		}
		counts["all"]++
		counts[a.Health.Band]++
		if a.Watched {
			counts["watched"]++
		}
		if a.Health.InRenewal {
			counts["renewal"]++
		}
		if a.Owner != nil && a.Owner.ID == user.ID {
			counts["mine"]++
		}
		switch view {
		case services.BandAtRisk, services.BandWatch, services.BandHealthy:
			if a.Health.Band != view {
				continue
			}
		case "watched":
			if !a.Watched {
				continue
			}
		case "renewal":
			if !a.Health.InRenewal {
				continue
			}
		case "mine":
			if a.Owner == nil || a.Owner.ID != user.ID {
				continue
			}
		}
		if search != "" && !strings.Contains(strings.ToLower(a.Name), search) && !strings.Contains(strings.ToLower(a.Tier), search) {
			continue
		}
		filtered = append(filtered, *a)
	}

	switch q.Get("sort") {
	case "name":
		sort.SliceStable(filtered, func(i, j int) bool { return strings.ToLower(filtered[i].Name) < strings.ToLower(filtered[j].Name) })
	case "renewal":
		sort.SliceStable(filtered, func(i, j int) bool {
			di, dj := filtered[i].Health.DaysToRenewal, filtered[j].Health.DaysToRenewal
			if di < 0 {
				di = 1 << 30
			}
			if dj < 0 {
				dj = 1 << 30
			}
			return di < dj
		})
	case "value":
		sort.SliceStable(filtered, func(i, j int) bool { return filtered[i].ContractValue > filtered[j].ContractValue })
	default: // worst health first, then value
		sort.SliceStable(filtered, func(i, j int) bool {
			if filtered[i].Health.Score != filtered[j].Health.Score {
				return filtered[i].Health.Score < filtered[j].Health.Score
			}
			return filtered[i].ContractValue > filtered[j].ContractValue
		})
	}

	data["Accounts"] = toAccountViews(filtered)
	data["Counts"] = counts
	data["View"] = view
	data["Query"] = q.Get("q")
	data["Sort"] = q.Get("sort")
	data["Subdomain"] = services.LoadZendeskSettings(h.configGetter()).Subdomain
	data["TotalSynced"] = len(scored)
	h.renderTemplate(w, "templates/accounts/index.html", data)
}

// AccountDetailHandler shows one account's health breakdown and activity.
func (h *AppHandler) AccountDetailHandler(w http.ResponseWriter, r *http.Request, slackService *services.SlackService) {
	orgID, err := strconv.ParseInt(mux.Vars(r)["id"], 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data, err := h.getCommonData(r, "Account")
	if err != nil {
		http.Error(w, "Unable to retrieve common data", http.StatusInternalServerError)
		return
	}
	cfg := services.LoadCustomerSuccessSettings(h.configGetter())
	scored, err := services.BuildScoredAccounts(r.Context(), h.DB, cfg, time.Now())
	if err != nil {
		http.Error(w, "Unable to load account", http.StatusInternalServerError)
		return
	}
	var acct *services.ScoredAccount
	for i := range scored {
		if scored[i].OrgID == orgID {
			acct = &scored[i]
			break
		}
	}
	if acct == nil {
		http.NotFound(w, r)
		return
	}
	data["Title"] = acct.Name
	data["Account"] = toAccountViews([]services.ScoredAccount{*acct})[0]
	data["Settings"] = cfg
	zd := services.LoadZendeskSettings(h.configGetter())
	data["Subdomain"] = zd.Subdomain

	history, _ := models.GetHealthHistory(r.Context(), h.DB, orgID, time.Now().AddDate(0, 0, -90))
	weekly, _ := models.GetWeeklyTicketVolume(r.Context(), h.DB, orgID, time.Now().AddDate(0, 0, -84))
	data["HealthHistoryJSON"] = mustJSON(history)
	data["WeeklyJSON"] = mustJSON(weekly)
	data["HasHistory"] = len(history) > 1

	users, _ := models.GetAllUsers(h.DB)
	data["Users"] = users
	data["SlackChannels"] = buildChannelList(slackService)

	// Recent tickets are read live from Zendesk and never stored.
	if zc, err := services.NewZendeskClientFromSettings(zd, h.DB, &http.Client{}); err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		tickets, terr := zc.RecentOrganizationTickets(ctx, orgID, 10)
		cancel()
		if terr != nil {
			data["TicketsError"] = "Couldn't load recent tickets from Zendesk."
		}
		data["Tickets"] = tickets
	}

	h.renderTemplate(w, "templates/accounts/detail.html", data)
}

// AccountWatchHandler toggles watching and the alert channel for an account.
func (h *AppHandler) AccountWatchHandler(w http.ResponseWriter, r *http.Request) {
	orgID, err := strconv.ParseInt(mux.Vars(r)["id"], 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	watched := lastFormValue(r, "watched") == "true" // hidden "false" + checkbox "true"
	if err := models.SetAccountWatch(r.Context(), h.DB, orgID, watched, r.FormValue("channel_id"), r.FormValue("channel_name")); err != nil {
		http.Error(w, "Unable to update account", http.StatusInternalServerError)
		return
	}
	redirectBack(w, r, "/accounts/"+strconv.FormatInt(orgID, 10))
}

// AccountOwnerHandler assigns a TicketPulse owner (admins only).
func (h *AppHandler) AccountOwnerHandler(w http.ResponseWriter, r *http.Request) {
	if h.getCurrentUser(r).Role != models.AdminRole {
		http.Error(w, "Only admins can assign owners", http.StatusForbidden)
		return
	}
	orgID, err := strconv.ParseInt(mux.Vars(r)["id"], 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var owner *int
	if v, err := strconv.Atoi(r.FormValue("owner_user_id")); err == nil && v > 0 {
		owner = &v
	}
	if err := models.SetAccountOwner(r.Context(), h.DB, orgID, owner); err != nil {
		http.Error(w, "Unable to update owner", http.StatusInternalServerError)
		return
	}
	redirectBack(w, r, "/accounts/"+strconv.FormatInt(orgID, 10))
}

func redirectBack(w http.ResponseWriter, r *http.Request, fallback string) {
	if next := r.FormValue("next"); strings.HasPrefix(next, "/") && !strings.HasPrefix(next, "//") {
		fallback = next
	}
	http.Redirect(w, r, fallback, http.StatusSeeOther)
}

func mustJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return "[]"
	}
	return string(b)
}
