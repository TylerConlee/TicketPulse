package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nukosuke/go-zendesk/zendesk"
	"github.com/stretchr/testify/assert"
)

func TestIsNewTicket(t *testing.T) {
	now := time.Now()
	// The previous poll started 5m40s ago (5 minute sleep + a 40s poll).
	window := PollWindow{Since: now.Add(-5*time.Minute - 40*time.Second), Now: now}

	tests := []struct {
		name      string
		createdAt *time.Time
		expected  bool
	}{
		{"created just now", ptrTime(now), true},
		{"created just after the previous poll started", ptrTime(window.Since.Add(5 * time.Second)), true},
		{"created just before the previous poll (inside search overlap)", ptrTime(window.Since.Add(-2 * time.Minute)), true},
		{"created before the overlap", ptrTime(window.Since.Add(-searchOverlap - time.Minute)), false},
		{"created a day ago", ptrTime(now.Add(-24 * time.Hour)), false},
		{"no created_at", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ticket := zendesk.Ticket{CreatedAt: tt.createdAt}
			assert.Equal(t, tt.expected, isNewTicket(&ticket, window))
		})
	}

	t.Run("catch-up after an outage is bounded", func(t *testing.T) {
		long := PollWindow{Since: now.Add(-72 * time.Hour), Now: now}
		ticket := zendesk.Ticket{CreatedAt: ptrTime(now.Add(-48 * time.Hour))}
		assert.False(t, isNewTicket(&ticket, long))
	})
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestIsUpdatedTicket(t *testing.T) {
	now := time.Now()
	lastPollTime := now.Add(-5 * time.Minute)

	tests := []struct {
		name         string
		updatedAt    time.Time
		lastPollTime time.Time
		expected     bool
	}{
		{
			name:         "Ticket updated after last poll",
			updatedAt:    now.Add(-2 * time.Minute),
			lastPollTime: lastPollTime,
			expected:     true,
		},
		{
			name:         "Ticket updated at last poll time",
			updatedAt:    lastPollTime,
			lastPollTime: lastPollTime,
			expected:     false,
		},
		{
			name:         "Ticket updated before last poll",
			updatedAt:    now.Add(-10 * time.Minute),
			lastPollTime: lastPollTime,
			expected:     false,
		},
		{
			name:         "Ticket updated just now",
			updatedAt:    now,
			lastPollTime: lastPollTime,
			expected:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updatedAt := tt.updatedAt
			ticket := zendesk.Ticket{
				UpdatedAt: &updatedAt,
			}
			result := isUpdatedTicket(&ticket, tt.lastPollTime)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestSlaConditionMatches_MetricTypes(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name          string
		metric        SLAPolicyMetric
		expectedLabel string
		expectedColor string
		expectedType  string
		shouldMatch   bool
	}{
		{
			name: "Reply time metric - first_reply_time",
			metric: SLAPolicyMetric{
				BreachAt: now.Add(2*time.Hour + 30*time.Minute),
				Stage:    "active",
				Metric:   "first_reply_time",
			},
			expectedLabel: "Less than 3 hours remaining",
			expectedColor: "#3498DB",
			expectedType:  MetricTypeReply,
			shouldMatch:   true,
		},
		{
			name: "Reply time metric - reply_time",
			metric: SLAPolicyMetric{
				BreachAt: now.Add(2*time.Hour + 30*time.Minute),
				Stage:    "active",
				Metric:   "reply_time",
			},
			expectedLabel: "Less than 3 hours remaining",
			expectedColor: "#3498DB",
			expectedType:  MetricTypeReply,
			shouldMatch:   true,
		},
		{
			name: "Resolution time metric - resolution_time",
			metric: SLAPolicyMetric{
				BreachAt: now.Add(1*time.Hour + 30*time.Minute),
				Stage:    "active",
				Metric:   "resolution_time",
			},
			expectedLabel: "Less than 2 hours remaining",
			expectedColor: "#F1C40F",
			expectedType:  MetricTypeResolution,
			shouldMatch:   true,
		},
		{
			name: "Resolution time metric - full_resolution_time",
			metric: SLAPolicyMetric{
				BreachAt: now.Add(1*time.Hour + 30*time.Minute),
				Stage:    "active",
				Metric:   "full_resolution_time",
			},
			expectedLabel: "Less than 2 hours remaining",
			expectedColor: "#F1C40F",
			expectedType:  MetricTypeResolution,
			shouldMatch:   true,
		},
		{
			name: "Unknown metric type",
			metric: SLAPolicyMetric{
				BreachAt: now.Add(1 * time.Hour),
				Stage:    "active",
				Metric:   "unknown_metric",
			},
			shouldMatch: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			label, color, metricType, matches := SlaConditionMatches(&tt.metric)

			assert.Equal(t, tt.shouldMatch, matches)
			if matches {
				assert.Equal(t, tt.expectedLabel, label)
				assert.Equal(t, tt.expectedColor, color)
				assert.Equal(t, tt.expectedType, metricType)
			}
		})
	}
}

func TestSlaConditionMatches_TimeThresholds(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name          string
		breachAt      time.Time
		expectedLabel string
		expectedColor string
		shouldMatch   bool
	}{
		{
			name:        "More than 3 hours - no alert",
			breachAt:    now.Add(4 * time.Hour),
			shouldMatch: false,
		},
		{
			name:          "Less than 3 hours",
			breachAt:      now.Add(2*time.Hour + 30*time.Minute),
			expectedLabel: "Less than 3 hours remaining",
			expectedColor: "#3498DB",
			shouldMatch:   true,
		},
		{
			name:          "Less than 2 hours",
			breachAt:      now.Add(1*time.Hour + 30*time.Minute),
			expectedLabel: "Less than 2 hours remaining",
			expectedColor: "#F1C40F",
			shouldMatch:   true,
		},
		{
			name:          "Less than 1 hour",
			breachAt:      now.Add(45 * time.Minute),
			expectedLabel: "Less than 1 hour remaining",
			expectedColor: "#FFA500",
			shouldMatch:   true,
		},
		{
			name:          "Less than 30 minutes",
			breachAt:      now.Add(20 * time.Minute),
			expectedLabel: "Less than 30 minutes remaining",
			expectedColor: "#FF8C00",
			shouldMatch:   true,
		},
		{
			name:          "Less than 15 minutes",
			breachAt:      now.Add(10 * time.Minute),
			expectedLabel: "Less than 15 minutes remaining",
			expectedColor: "#FF0000",
			shouldMatch:   true,
		},
		{
			name:          "SLA Breached",
			breachAt:      now.Add(-5 * time.Minute),
			expectedLabel: "BREACHED",
			expectedColor: "#FF0000",
			shouldMatch:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			metric := SLAPolicyMetric{
				BreachAt: tt.breachAt,
				Stage:    "active",
				Metric:   "reply_time",
			}

			label, color, _, matches := SlaConditionMatches(&metric)

			assert.Equal(t, tt.shouldMatch, matches)
			if matches {
				assert.Equal(t, tt.expectedLabel, label)
				assert.Equal(t, tt.expectedColor, color)
			}
		})
	}
}

func TestSlaConditionMatches_InactiveStage(t *testing.T) {
	now := time.Now()

	metric := SLAPolicyMetric{
		BreachAt: now.Add(1 * time.Hour),
		Stage:    "inactive",
		Metric:   "reply_time",
	}

	_, _, _, matches := SlaConditionMatches(&metric)
	assert.False(t, matches, "Inactive metrics should not match")
}

func TestSlaConditionMatches_CompletedStage(t *testing.T) {
	now := time.Now()

	metric := SLAPolicyMetric{
		BreachAt: now.Add(1 * time.Hour),
		Stage:    "completed",
		Metric:   "reply_time",
	}

	_, _, _, matches := SlaConditionMatches(&metric)
	assert.False(t, matches, "Completed metrics should not match")
}

func TestNewPollingState(t *testing.T) {
	before := time.Now().Add(-5 * time.Minute)
	state := NewPollingState()
	after := time.Now().Add(-5 * time.Minute)

	// The lastPollTime should be approximately 5 minutes before now
	assert.True(t, state.lastPollTime.After(before.Add(-time.Second)) || state.lastPollTime.Equal(before.Add(-time.Second)))
	assert.True(t, state.lastPollTime.Before(after.Add(time.Second)) || state.lastPollTime.Equal(after.Add(time.Second)))
}

func TestAlertTypeConstants(t *testing.T) {
	// Verify alert type constants are defined correctly
	assert.Equal(t, "new_ticket", AlertTypeNewTicket)
	assert.Equal(t, "ticket_update", AlertTypeTicketUpdate)
	assert.Equal(t, "sla_deadline", AlertTypeSLABreach)
	assert.Equal(t, "sla_reply", AlertTypeSLAReply)
	assert.Equal(t, "sla_resolution", AlertTypeSLAResolution)
}

func TestMetricTypeConstants(t *testing.T) {
	// Verify metric type constants are defined correctly
	assert.Equal(t, "reply_time", MetricTypeReply)
	assert.Equal(t, "resolution_time", MetricTypeResolution)
}

func TestGetSLALabel(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	slaData := map[int64]SLAInfo{
		100: {PolicyMetrics: []SLAPolicyMetric{
			{Metric: "full_resolution_time", Stage: "active", BreachAt: now.Add(26 * time.Hour)},
			{Metric: "next_reply_time", Stage: "active", BreachAt: now.Add(2*time.Hour + 30*time.Minute)},
			{Metric: "first_reply_time", Stage: "achieved", BreachAt: now.Add(-time.Hour)},
		}},
		101: {PolicyMetrics: []SLAPolicyMetric{{Metric: "next_reply_time", Stage: "active", BreachAt: now.Add(-45 * time.Minute)}}},
		102: {PolicyMetrics: []SLAPolicyMetric{}},
	}
	label := func(id int64) string { return GetSLALabel(&zendesk.Ticket{ID: id}, slaData, now) }
	assert.Equal(t, "next_reply_time: breaches in 2h 30m", label(100), "most urgent active metric")
	assert.Equal(t, "next_reply_time: breached 45m ago", label(101))
	assert.Equal(t, "No active SLA", label(102))
	assert.Equal(t, "No SLA", label(999))
}

func TestAssignTicket_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPut, r.Method)
		assert.Contains(t, r.URL.Path, "/tickets/100.json")

		var body struct {
			Ticket zendesk.Ticket `json:"ticket"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		assert.Equal(t, int64(42), body.Ticket.AssigneeID)

		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"ticket": map[string]interface{}{
				"id":          100,
				"assignee_id": 42,
			},
		})
	}))
	defer server.Close()

	client := createTestZendeskClientWithLibrary(server)
	err := client.AssignTicket(100, 42)
	assert.NoError(t, err)
}

func TestAssignTicket_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := createTestZendeskClientWithLibrary(server)
	err := client.AssignTicket(100, 42)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to assign ticket")
}

func TestAddInternalNote_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPut, r.Method)
		assert.Contains(t, r.URL.Path, "/tickets/200.json")

		var body struct {
			Ticket struct {
				Comment zendesk.TicketComment `json:"comment"`
			} `json:"ticket"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		assert.Equal(t, "Test note body", body.Ticket.Comment.Body)
		assert.NotNil(t, body.Ticket.Comment.Public)
		assert.False(t, *body.Ticket.Comment.Public)

		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{})
	}))
	defer server.Close()

	client := createTestZendeskClientWithLibrary(server)
	err := client.AddInternalNote(200, "Test note body")
	assert.NoError(t, err)
}

func TestAddInternalNote_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	client := createTestZendeskClientWithLibrary(server)
	err := client.AddInternalNote(200, "Test note")
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "failed to add internal note")
}

// createTestZendeskClientWithLibrary creates a ZendeskClient with a real
// go-zendesk Client that points at the given test server, for testing methods
// that use the library client (AssignTicket, AddInternalNote, etc.).
func createTestZendeskClientWithLibrary(server *httptest.Server) *ZendeskClient {
	zdClient, _ := zendesk.NewClient(server.Client())
	_ = zdClient.SetEndpointURL(server.URL)
	zdClient.SetCredential(zendesk.NewAPITokenCredential("test@example.com", "test-token"))

	return &ZendeskClient{
		client:            zdClient,
		httpClient:        server.Client(),
		Subdomain:         "test",
		Email:             "test@example.com",
		APIToken:          "test-token",
		requesterCache:    make(map[int64]*User),
		organizationCache: make(map[int64]*Organization),
	}
}
