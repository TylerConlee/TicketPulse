package services

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/nukosuke/go-zendesk/zendesk"
)

// AnyTag is the rule tag meaning "don't require a tag". Such rules must have at
// least one condition so they can't fire on every ticket.
const AnyTag = "*"

// RuleConditions narrow when an alert rule fires. Within a list any value matches
// (OR); across lists every non-empty list must match (AND).
type RuleConditions struct {
	OrgIDs       []int64          `json:"org_ids,omitempty"`
	OrgNames     []string         `json:"org_names,omitempty"` // display only
	Priorities   []string         `json:"priorities,omitempty"`
	Statuses     []string         `json:"statuses,omitempty"`
	GroupIDs     []int64          `json:"group_ids,omitempty"`
	GroupNames   []string         `json:"group_names,omitempty"` // display only
	CustomFields []FieldCondition `json:"custom_fields,omitempty"`
}

// FieldCondition matches a ticket custom field value (case-insensitive).
type FieldCondition struct {
	ID    int64  `json:"id"`
	Title string `json:"title,omitempty"` // display only
	Value string `json:"value"`
}

// ParseRuleConditions decodes stored conditions; invalid or empty JSON yields none.
func ParseRuleConditions(raw string) *RuleConditions {
	var c RuleConditions
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &c)
	}
	return &c
}

// IsEmpty reports whether no conditions are set.
func (c *RuleConditions) IsEmpty() bool {
	return len(c.OrgIDs) == 0 && len(c.Priorities) == 0 && len(c.Statuses) == 0 && len(c.GroupIDs) == 0 && len(c.CustomFields) == 0
}

// JSON encodes the conditions ("" when empty).
func (c *RuleConditions) JSON() string {
	if c.IsEmpty() {
		return ""
	}
	b, _ := json.Marshal(c)
	return string(b)
}

// Matches reports whether a ticket satisfies the conditions.
func (c *RuleConditions) Matches(t *zendesk.Ticket) bool {
	if len(c.OrgIDs) > 0 && !containsInt64(c.OrgIDs, t.OrganizationID) {
		return false
	}
	if len(c.Priorities) > 0 && !containsFold(c.Priorities, t.Priority) {
		return false
	}
	if len(c.Statuses) > 0 && !containsFold(c.Statuses, t.Status) {
		return false
	}
	if len(c.GroupIDs) > 0 {
		gid, _ := strconv.ParseInt(t.GroupID.String(), 10, 64)
		if !containsInt64(c.GroupIDs, gid) {
			return false
		}
	}
	for _, fc := range c.CustomFields {
		if !customFieldMatches(t.CustomFields, fc) {
			return false
		}
	}
	return true
}

func customFieldMatches(fields []zendesk.CustomField, fc FieldCondition) bool {
	want := strings.TrimSpace(strings.ToLower(fc.Value))
	for _, f := range fields {
		if f.ID != fc.ID {
			continue
		}
		switch v := f.Value.(type) {
		case string:
			return strings.EqualFold(v, want)
		case bool:
			return strconv.FormatBool(v) == want
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64) == want
		case []interface{}: // multi-select
			for _, item := range v {
				if s, ok := item.(string); ok && strings.EqualFold(s, want) {
					return true
				}
			}
		case []string:
			return containsFold(v, want)
		}
		return false
	}
	return false
}

// Summary is a short human description, e.g. "Org: Acme · Priority: urgent".
func (c *RuleConditions) Summary() string {
	var parts []string
	if len(c.OrgIDs) > 0 {
		parts = append(parts, "Org: "+namesOrIDs(c.OrgNames, c.OrgIDs))
	}
	if len(c.Priorities) > 0 {
		parts = append(parts, "Priority: "+strings.Join(c.Priorities, ", "))
	}
	if len(c.Statuses) > 0 {
		parts = append(parts, "Status: "+strings.Join(c.Statuses, ", "))
	}
	if len(c.GroupIDs) > 0 {
		parts = append(parts, "Group: "+namesOrIDs(c.GroupNames, c.GroupIDs))
	}
	for _, f := range c.CustomFields {
		label := f.Title
		if label == "" {
			label = fmt.Sprintf("Field %d", f.ID)
		}
		parts = append(parts, fmt.Sprintf("%s = %s", label, f.Value))
	}
	return strings.Join(parts, " · ")
}

func namesOrIDs(names []string, ids []int64) string {
	if len(names) == len(ids) && len(names) > 0 {
		return strings.Join(names, ", ")
	}
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(s, ", ")
}

func containsInt64(list []int64, v int64) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

// RuleMatchesTicket applies a rule's tag requirement and conditions to a ticket.
func RuleMatchesTicket(tag string, conds *RuleConditions, t *zendesk.Ticket) bool {
	if tag != AnyTag {
		found := false
		for _, tt := range t.Tags {
			if tt == tag {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return conds.Matches(t)
}
