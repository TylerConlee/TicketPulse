package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// OrgField is a Zendesk organization custom field definition.
type OrgField struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	Type   string `json:"type"`
	Active bool   `json:"active"`
}

// ZOrganization is the subset of a Zendesk organization TicketPulse uses.
type ZOrganization struct {
	ID                 int64                  `json:"id"`
	Name               string                 `json:"name"`
	Tags               []string               `json:"tags"`
	OrganizationFields map[string]interface{} `json:"organization_fields"`
	UpdatedAt          string                 `json:"updated_at"`
}

// FieldString returns a custom field value as a string.
func (o ZOrganization) FieldString(key string) string {
	if key == "" || o.OrganizationFields == nil {
		return ""
	}
	switch v := o.OrganizationFields[key].(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

// FieldNumber parses a numeric custom field ("$120,000.00" style text included).
func (o ZOrganization) FieldNumber(key string) float64 {
	s := o.FieldString(key)
	s = strings.NewReplacer("$", "", ",", "", "€", "", "£", "", " ", "").Replace(s)
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

// IncTicket is the ticket metadata returned by the incremental export.
type IncTicket struct {
	ID                 int64    `json:"id"`
	OrganizationID     *int64   `json:"organization_id"`
	Status             string   `json:"status"`
	Priority           string   `json:"priority"`
	Tags               []string `json:"tags"`
	CreatedAt          time.Time
	UpdatedAt          time.Time
	SatisfactionRating struct {
		Score string `json:"score"`
	} `json:"satisfaction_rating"`
}

// UnmarshalJSON tolerates Zendesk's timestamp format and null ratings.
func (t *IncTicket) UnmarshalJSON(b []byte) error {
	type alias IncTicket
	aux := struct {
		*alias
		CreatedAt string `json:"created_at"`
		UpdatedAt string `json:"updated_at"`
	}{alias: (*alias)(t)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	t.CreatedAt, _ = time.Parse(time.RFC3339, aux.CreatedAt)
	t.UpdatedAt, _ = time.Parse(time.RFC3339, aux.UpdatedAt)
	return nil
}

// TicketSummary is a ticket shown live on an account page (never stored).
type TicketSummary struct {
	ID        int64     `json:"id"`
	Subject   string    `json:"subject"`
	Status    string    `json:"status"`
	Priority  string    `json:"priority"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListOrganizationFields returns the account's organization field definitions.
func (zc *ZendeskClient) ListOrganizationFields(ctx context.Context) ([]OrgField, error) {
	var all []OrgField
	next := zc.apiURL("/api/v2/organization_fields.json?page[size]=100")
	for next != "" {
		var out struct {
			Fields []OrgField `json:"organization_fields"`
			Meta   struct {
				HasMore bool `json:"has_more"`
			} `json:"meta"`
			Links struct {
				Next string `json:"next"`
			} `json:"links"`
		}
		if err := zc.getJSON(ctx, next, &out); err != nil {
			return nil, fmt.Errorf("organization fields: %w", err)
		}
		all = append(all, out.Fields...)
		next = ""
		if out.Meta.HasMore {
			next = out.Links.Next
		}
	}
	return all, nil
}

// ListUserFields returns the account's user field definitions.
func (zc *ZendeskClient) ListUserFields(ctx context.Context) ([]OrgField, error) {
	var all []OrgField
	next := zc.apiURL("/api/v2/user_fields.json?page[size]=100")
	for next != "" {
		var out struct {
			Fields []OrgField `json:"user_fields"`
			Meta   struct {
				HasMore bool `json:"has_more"`
			} `json:"meta"`
			Links struct {
				Next string `json:"next"`
			} `json:"links"`
		}
		if err := zc.getJSON(ctx, next, &out); err != nil {
			return nil, fmt.Errorf("user fields: %w", err)
		}
		all = append(all, out.Fields...)
		next = ""
		if out.Meta.HasMore {
			next = out.Links.Next
		}
	}
	return all, nil
}

// EachOrganization pages through every organization.
func (zc *ZendeskClient) EachOrganization(ctx context.Context, fn func([]ZOrganization) error) error {
	next := zc.apiURL("/api/v2/organizations.json?page[size]=100")
	for next != "" {
		var out struct {
			Organizations []ZOrganization `json:"organizations"`
			Meta          struct {
				HasMore bool `json:"has_more"`
			} `json:"meta"`
			Links struct {
				Next string `json:"next"`
			} `json:"links"`
		}
		if err := zc.getJSON(ctx, next, &out); err != nil {
			return fmt.Errorf("organizations: %w", err)
		}
		if err := fn(out.Organizations); err != nil {
			return err
		}
		next = ""
		if out.Meta.HasMore {
			next = out.Links.Next
		}
	}
	return nil
}

// IncrementalTicketsPage is one page of the cursor-based incremental export.
type IncrementalTicketsPage struct {
	Tickets     []IncTicket
	AfterCursor string
	EndOfStream bool
}

// IncrementalTickets fetches one page of the incremental ticket export. Pass a
// cursor to continue, or a start time to begin. Requires the OAuth client's owner
// to be a Zendesk admin.
func (zc *ZendeskClient) IncrementalTickets(ctx context.Context, cursor string, start time.Time) (IncrementalTicketsPage, error) {
	q := url.Values{}
	if cursor != "" {
		q.Set("cursor", cursor)
	} else {
		q.Set("start_time", strconv.FormatInt(start.Unix(), 10))
	}
	q.Set("per_page", "1000")
	q.Set("exclude_deleted", "true")
	var out struct {
		Tickets     []IncTicket `json:"tickets"`
		AfterCursor string      `json:"after_cursor"`
		EndOfStream bool        `json:"end_of_stream"`
	}
	if err := zc.getJSON(ctx, zc.apiURL("/api/v2/incremental/tickets/cursor.json?"+q.Encode()), &out); err != nil {
		return IncrementalTicketsPage{}, fmt.Errorf("incremental ticket export: %w", err)
	}
	return IncrementalTicketsPage{Tickets: out.Tickets, AfterCursor: out.AfterCursor, EndOfStream: out.EndOfStream}, nil
}

// RecentOrganizationTickets returns an organization's most recently updated
// tickets, live from Zendesk.
func (zc *ZendeskClient) RecentOrganizationTickets(ctx context.Context, orgID int64, limit int) ([]TicketSummary, error) {
	q := url.Values{}
	q.Set("query", fmt.Sprintf("type:ticket organization:%d", orgID))
	q.Set("sort_by", "updated_at")
	q.Set("sort_order", "desc")
	q.Set("per_page", strconv.Itoa(limit))
	var out struct {
		Results []TicketSummary `json:"results"`
	}
	if err := zc.getJSON(ctx, zc.apiURL("/api/v2/search.json?"+q.Encode()), &out); err != nil {
		return nil, err
	}
	if len(out.Results) > limit {
		out.Results = out.Results[:limit]
	}
	return out.Results, nil
}
