package services

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"

	"github.com/nukosuke/go-zendesk/zendesk"

	"github.com/TylerConlee/TicketPulse/models"
)

// NamedID is an id/name pair for pickers.
type NamedID struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TicketFieldDef is a custom ticket field usable in rule conditions.
type TicketFieldDef struct {
	ID      int64  `json:"id"`
	Title   string `json:"title"`
	Type    string `json:"type"`
	Options []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"options,omitempty"`
}

// ListGroups returns the account's agent groups.
func (zc *ZendeskClient) ListGroups(ctx context.Context) ([]NamedID, error) {
	var all []NamedID
	next := zc.apiURL("/api/v2/groups.json?page[size]=100")
	for next != "" {
		var out struct {
			Groups []NamedID `json:"groups"`
			Meta   struct {
				HasMore bool `json:"has_more"`
			} `json:"meta"`
			Links struct {
				Next string `json:"next"`
			} `json:"links"`
		}
		if err := zc.getJSON(ctx, next, &out); err != nil {
			return nil, fmt.Errorf("groups: %w", err)
		}
		all = append(all, out.Groups...)
		next = ""
		if out.Meta.HasMore {
			next = out.Links.Next
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all, nil
}

// ListCustomTicketFields returns active, admin-created ticket fields.
func (zc *ZendeskClient) ListCustomTicketFields(ctx context.Context) ([]TicketFieldDef, error) {
	var out struct {
		Fields []struct {
			TicketFieldDef
			Active    bool `json:"active"`
			Removable bool `json:"removable"`
			Custom    []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"custom_field_options"`
		} `json:"ticket_fields"`
	}
	if err := zc.getJSON(ctx, zc.apiURL("/api/v2/ticket_fields.json"), &out); err != nil {
		return nil, fmt.Errorf("ticket fields: %w", err)
	}
	var fields []TicketFieldDef
	for _, f := range out.Fields {
		if !f.Active || !f.Removable {
			continue // system fields (status, priority, group...) have dedicated conditions
		}
		def := f.TicketFieldDef
		def.Options = f.Custom
		fields = append(fields, def)
	}
	sort.Slice(fields, func(i, j int) bool { return fields[i].Title < fields[j].Title })
	return fields, nil
}

// AutocompleteOrganizations searches organizations by name prefix.
func (zc *ZendeskClient) AutocompleteOrganizations(ctx context.Context, q string) ([]NamedID, error) {
	var out struct {
		Organizations []NamedID `json:"organizations"`
	}
	if err := zc.getJSON(ctx, zc.apiURL("/api/v2/organizations/autocomplete.json?name="+url.QueryEscape(q)), &out); err != nil {
		return nil, err
	}
	return out.Organizations, nil
}

// RulePreview reports how a rule would have matched recent tickets.
type RulePreview struct {
	Days    int             `json:"days"`
	Scanned int             `json:"scanned"`
	Matched int             `json:"matched"`
	Capped  bool            `json:"capped"`
	Samples []TicketSummary `json:"samples"`
}

// PreviewRule runs a rule's tag and conditions against tickets updated in the
// last `days` days (up to 300 tickets).
func (zc *ZendeskClient) PreviewRule(ctx context.Context, tag string, conds *RuleConditions, days int) (RulePreview, error) {
	if days <= 0 {
		days = 7
	}
	query := fmt.Sprintf("type:ticket updated>%s", models.Now().AddDate(0, 0, -days).Format("2006-01-02"))
	if tag != AnyTag && tag != "" {
		query += " tags:" + strconv.Quote(tag)
	}
	q := url.Values{}
	q.Set("query", query)
	q.Set("sort_by", "updated_at")
	q.Set("sort_order", "desc")
	q.Set("per_page", "100")
	next := zc.apiURL("/api/v2/search.json?" + q.Encode())

	p := RulePreview{Days: days}
	for page := 0; next != "" && page < 3; page++ {
		var out struct {
			Results  []zendesk.Ticket `json:"results"`
			NextPage string           `json:"next_page"`
		}
		if err := zc.getJSON(ctx, next, &out); err != nil {
			return p, err
		}
		for i := range out.Results {
			t := &out.Results[i]
			p.Scanned++
			if RuleMatchesTicket(orDefault(tag, AnyTag), conds, t) {
				p.Matched++
				if len(p.Samples) < 8 {
					ts := TicketSummary{ID: t.ID, Subject: t.Subject, Status: t.Status, Priority: t.Priority}
					if t.CreatedAt != nil {
						ts.CreatedAt = *t.CreatedAt
					}
					if t.UpdatedAt != nil {
						ts.UpdatedAt = *t.UpdatedAt
					}
					p.Samples = append(p.Samples, ts)
				}
			}
		}
		next = out.NextPage
		if page == 2 && next != "" {
			p.Capped = true
		}
	}
	return p, nil
}
