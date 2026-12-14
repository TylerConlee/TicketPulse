// Package integrations is the registry of the tools TicketPulse connects to.
// Zendesk and Slack are required; CRMs, issue trackers and identity providers
// are optional and appear here as they're added.
//
// Features ask for a capability ("accounts.read"), never a vendor, so a
// feature that needs account data works with whichever connected tool
// provides it. Every integration also says exactly what it writes, if
// anything, so the Integrations page can show it.
package integrations

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// Kind groups integrations by the role they play.
type Kind string

const (
	KindHelpdesk Kind = "helpdesk"
	KindChat     Kind = "chat"
	KindCRM      Kind = "crm"
	KindIssues   Kind = "issues"
	KindIdentity Kind = "identity"
)

// Capability is something a connected tool lets TicketPulse do.
type Capability string

const (
	TicketsRead         Capability = "tickets.read"         // read tickets, comments, SLAs, CSAT
	TicketsWrite        Capability = "tickets.write"        // change tickets (assign, internal notes)
	AccountsRead        Capability = "accounts.read"        // read customer accounts and their fields
	FieldsRead          Capability = "fields.read"          // list field definitions for the field picker
	MessagesPost        Capability = "messages.post"        // post to channels
	MessagesDirect      Capability = "messages.direct"      // send direct messages
	MessagesInteractive Capability = "messages.interactive" // receive button presses
	PeopleLookup        Capability = "people.lookup"        // find people by email
)

// Describe explains a capability in words for the Integrations page.
func (c Capability) Describe() string {
	switch c {
	case TicketsRead:
		return "Read tickets, comments, SLA targets and satisfaction ratings"
	case TicketsWrite:
		return "Update tickets"
	case AccountsRead:
		return "Read customer accounts and their fields"
	case FieldsRead:
		return "List field definitions for field pickers"
	case MessagesPost:
		return "Post to channels"
	case MessagesDirect:
		return "Send direct messages"
	case MessagesInteractive:
		return "Receive button presses"
	case PeopleLookup:
		return "Look people up by email"
	}
	return string(c)
}

// FieldOption is one allowed value of a dropdown or multi-select field.
type FieldOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// FieldDef describes one field a tool exposes, for the field picker.
type FieldDef struct {
	Source  string        `json:"source"` // integration ID, e.g. "zendesk"
	Object  string        `json:"object"` // e.g. "ticket", "organization", "company"
	Key     string        `json:"key"`    // the tool's stable identifier for the field
	Label   string        `json:"label"`
	Type    string        `json:"type"` // e.g. "text", "date", "decimal", "dropdown"
	Options []FieldOption `json:"options,omitempty"`
	Active  bool          `json:"active"`
}

// ErrNoFields is returned by FieldCatalog for objects a tool has no fields for.
var ErrNoFields = errors.New("this integration has no fields for that object")

// Integration is implemented once per tool.
//
// Connecting (entering credentials) happens on the integration's settings
// page; credentials are stored encrypted with SESSION_KEY like every other
// secret.
type Integration interface {
	ID() string // stable, lower case, e.g. "zendesk"
	Name() string
	Kind() Kind
	// Required integrations must be connected for TicketPulse to run.
	Required() bool
	// Configured reports whether credentials have been entered.
	Configured() bool
	// Capabilities lists what TicketPulse can do with the tool once connected.
	Capabilities() []Capability
	// Writes describes, in words, everything TicketPulse writes to the tool.
	// Empty means read-only.
	Writes() []string
	// FieldObjects lists the objects FieldCatalog supports, e.g. "ticket".
	FieldObjects() []string
	// SettingsURL is where an admin connects or changes it; GuideURL is its
	// setup guide.
	SettingsURL() string
	GuideURL() string
	// Test checks the connection with a live call and returns a short
	// description of what it found, such as who TicketPulse is signed in as.
	Test(ctx context.Context) (string, error)
	// FieldCatalog lists the fields of one object, live from the tool.
	FieldCatalog(ctx context.Context, object string) ([]FieldDef, error)
}

// CallStatus tracks the outcome of real API calls to one tool.
type CallStatus struct {
	LastSuccess time.Time
	LastError   string
	LastErrorAt time.Time
	Calls       int64
	Failures    int64
}

// Healthy reports whether the most recent call outcome was a success.
func (c *CallStatus) Healthy() bool {
	return c.LastErrorAt.IsZero() || c.LastSuccess.After(c.LastErrorAt)
}

// TestResult is the outcome of the last Test.
type TestResult struct {
	At     time.Time
	OK     bool
	Detail string
}

// Registry holds the integrations and their call history.
type Registry struct {
	mu    sync.Mutex
	items map[string]Integration
	calls map[string]*CallStatus
	tests map[string]*TestResult
	now   func() time.Time
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{
		items: map[string]Integration{},
		calls: map[string]*CallStatus{},
		tests: map[string]*TestResult{},
		now:   time.Now,
	}
}

// Default is the registry the app uses.
var Default = NewRegistry()

// Register adds or replaces an integration.
func (r *Registry) Register(in Integration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[in.ID()] = in
}

// Get finds an integration by ID.
func (r *Registry) Get(id string) (Integration, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	in, ok := r.items[id]
	return in, ok
}

// List returns every integration: required ones first, then by name.
func (r *Registry) List() []Integration {
	r.mu.Lock()
	out := make([]Integration, 0, len(r.items))
	for _, in := range r.items {
		out = append(out, in)
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Required() != out[j].Required() {
			return out[i].Required()
		}
		return out[i].Name() < out[j].Name()
	})
	return out
}

// Provider returns a configured integration with the capability. Features use
// this instead of naming a vendor.
func (r *Registry) Provider(c Capability) (Integration, bool) {
	for _, in := range r.List() {
		if !in.Configured() {
			continue
		}
		for _, have := range in.Capabilities() {
			if have == c {
				return in, true
			}
		}
	}
	return nil, false
}

// Has reports whether any configured integration has the capability.
func (r *Registry) Has(c Capability) bool {
	_, ok := r.Provider(c)
	return ok
}

// RecordCall records the outcome of one API call to integration id. A nil
// err is a success. Calls are recorded even before an integration registers.
func (r *Registry) RecordCall(id string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.calls[id]
	if st == nil {
		st = &CallStatus{}
		r.calls[id] = st
	}
	st.Calls++
	if err != nil {
		st.Failures++
		st.LastError = err.Error()
		st.LastErrorAt = r.now()
		return
	}
	st.LastSuccess = r.now()
}

// Calls returns a copy of the call history for id.
func (r *Registry) Calls(id string) *CallStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	if st := r.calls[id]; st != nil {
		cp := *st
		return &cp
	}
	return &CallStatus{}
}

// RunTest runs an integration's Test, records the result, and returns it.
func (r *Registry) RunTest(ctx context.Context, id string) (TestResult, error) {
	in, ok := r.Get(id)
	if !ok {
		return TestResult{}, errors.New("no integration " + id)
	}
	detail, err := in.Test(ctx)
	res := TestResult{At: r.now(), OK: err == nil, Detail: detail}
	if err != nil {
		res.Detail = err.Error()
	}
	r.mu.Lock()
	r.tests[id] = &res
	r.mu.Unlock()
	// The test's own API calls are recorded by the integration's transport.
	return res, nil
}

// LastTest returns the most recent Test result for id, or nil.
func (r *Registry) LastTest(id string) *TestResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.tests[id]; t != nil {
		cp := *t
		return &cp
	}
	return nil
}
