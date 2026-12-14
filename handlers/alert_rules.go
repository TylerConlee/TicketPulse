package handlers

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/services"
)

// conditionsFromForm reads rule conditions from the add-alert form. Picker values
// are "id|name" so names can be shown without another Zendesk lookup.
func conditionsFromForm(r *http.Request) services.RuleConditions {
	_ = r.ParseForm()
	var c services.RuleConditions
	splitPair := func(v string) (int64, string, bool) {
		idStr, name, _ := strings.Cut(v, "|")
		id, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
		if err != nil || id <= 0 {
			return 0, "", false
		}
		return id, strings.TrimSpace(name), true
	}
	for _, v := range r.Form["cond_org"] {
		if id, name, ok := splitPair(v); ok && !containsID(c.OrgIDs, id) {
			c.OrgIDs = append(c.OrgIDs, id)
			c.OrgNames = append(c.OrgNames, name)
		}
	}
	for _, v := range r.Form["cond_group"] {
		if id, name, ok := splitPair(v); ok && !containsID(c.GroupIDs, id) {
			c.GroupIDs = append(c.GroupIDs, id)
			c.GroupNames = append(c.GroupNames, name)
		}
	}
	allowed := map[string]bool{"low": true, "normal": true, "high": true, "urgent": true, "new": true, "open": true, "pending": true, "hold": true, "solved": true}
	for _, v := range r.Form["cond_priority"] {
		if allowed[v] {
			c.Priorities = append(c.Priorities, v)
		}
	}
	for _, v := range r.Form["cond_status"] {
		if allowed[v] {
			c.Statuses = append(c.Statuses, v)
		}
	}
	if id, title, ok := splitPair(r.FormValue("cond_field")); ok {
		if val := strings.TrimSpace(r.FormValue("cond_field_value")); val != "" {
			c.CustomFields = append(c.CustomFields, services.FieldCondition{ID: id, Title: title, Value: val})
		}
	}
	return c
}

func containsID(list []int64, v int64) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ruleTagFromForm returns the rule's tag, or AnyTag when "any tag" is chosen.
func ruleTagFromForm(r *http.Request) string {
	if r.FormValue("any_tag") == "true" {
		return services.AnyTag
	}
	return strings.TrimSpace(r.FormValue("tag"))
}

func (h *AppHandler) zendeskClient() (*services.ZendeskClient, error) {
	return services.NewZendeskClientFromSettings(services.LoadZendeskSettings(h.configGetter()), h.DB, &http.Client{})
}

// AlertOptionsHandler returns groups and custom ticket fields for the rule builder.
func (h *AppHandler) AlertOptionsHandler(w http.ResponseWriter, r *http.Request) {
	zc, err := h.zendeskClient()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Zendesk is not connected"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	groups, gerr := zc.ListGroups(ctx)
	fields, ferr := zc.ListCustomTicketFields(ctx)
	resp := map[string]interface{}{"groups": groups, "fields": fields}
	if gerr != nil || ferr != nil {
		resp["warning"] = "Some options couldn't be loaded from Zendesk."
	}
	writeJSON(w, http.StatusOK, resp)
}

// AlertOrgSearchHandler finds organizations by name, from synced accounts first,
// then live from Zendesk.
func (h *AppHandler) AlertOrgSearchHandler(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 {
		writeJSON(w, http.StatusOK, []services.NamedID{})
		return
	}
	var out []services.NamedID
	if rows, err := models.ListCSAccounts(r.Context(), h.DB); err == nil {
		lq := strings.ToLower(q)
		for i := range rows {
			a := &rows[i]
			if strings.Contains(strings.ToLower(a.Name), lq) {
				out = append(out, services.NamedID{ID: a.OrgID, Name: a.Name})
				if len(out) >= 15 {
					break
				}
			}
		}
	}
	if len(out) == 0 {
		if zc, err := h.zendeskClient(); err == nil {
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			defer cancel()
			out, _ = zc.AutocompleteOrganizations(ctx, q)
		}
	}
	if out == nil {
		out = []services.NamedID{}
	}
	writeJSON(w, http.StatusOK, out)
}

// AlertPreviewHandler shows which recent tickets a draft rule would match.
func (h *AppHandler) AlertPreviewHandler(w http.ResponseWriter, r *http.Request) {
	tag := ruleTagFromForm(r)
	conds := conditionsFromForm(r)
	if tag == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Enter a tag or choose \"Any tag\"."})
		return
	}
	if tag == services.AnyTag && conds.IsEmpty() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Rules without a tag need at least one condition."})
		return
	}
	zc, err := h.zendeskClient()
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Zendesk is not connected"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	preview, err := zc.PreviewRule(ctx, tag, &conds, 7)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Zendesk search failed: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"preview":   preview,
		"summary":   conds.Summary(),
		"subdomain": services.LoadZendeskSettings(h.configGetter()).Subdomain,
	})
}
