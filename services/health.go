package services

import (
	"sync"
	"time"
)

// Health records the runtime state of TicketPulse's integrations for the admin
// diagnostics page. It holds no ticket or customer data.
var Health = &ServiceHealth{}

// ServiceHealth is safe for concurrent use.
type ServiceHealth struct {
	mu sync.RWMutex
	s  HealthSnapshot
}

// HealthSnapshot is a point-in-time copy of ServiceHealth.
type HealthSnapshot struct {
	StartedAt time.Time

	LastPollAt       time.Time
	LastPollOK       time.Time
	LastPollDuration time.Duration
	LastPollError    string
	LastPollTickets  int
	ConsecutiveFails int

	TokenObtainedAt time.Time
	TokenExpiresAt  time.Time
	TokenScope      string
	TokenError      string
	TokenErrorAt    time.Time
	TokenRequests   int
}

func init() { Health.s.StartedAt = time.Now() }

// Snapshot returns a copy of the current state.
func (h *ServiceHealth) Snapshot() *HealthSnapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	snap := h.s
	return &snap
}

// RecordPoll stores the outcome of a polling cycle.
func (h *ServiceHealth) RecordPoll(started time.Time, tickets int, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.s.LastPollAt = started
	h.s.LastPollDuration = time.Since(started)
	h.s.LastPollTickets = tickets
	if err != nil {
		h.s.LastPollError = err.Error()
		h.s.ConsecutiveFails++
		return
	}
	h.s.LastPollError = ""
	h.s.LastPollOK = started
	h.s.ConsecutiveFails = 0
}

// RecordToken stores the outcome of an OAuth token request.
func (h *ServiceHealth) RecordToken(tok *OAuthToken, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.s.TokenRequests++
	if err != nil {
		h.s.TokenError = err.Error()
		h.s.TokenErrorAt = time.Now()
		return
	}
	h.s.TokenError = ""
	h.s.TokenObtainedAt = time.Now()
	h.s.TokenExpiresAt = tok.ExpiresAt
	h.s.TokenScope = tok.Scope
}
