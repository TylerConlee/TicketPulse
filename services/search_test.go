package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Above 1,000 results the Search API refuses page 11 (HTTP 422), which used to
// fail the whole poll. The SLA search must switch to the export endpoint and
// fetch SLAs with show_many instead.
func TestSearchTicketsWithActiveSLA_MoreThanSearchLimit(t *testing.T) {
	const total = 1250
	var exportCalls, showManyCalls int32
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/search.json":
			if r.URL.Query().Get("page") >= "11" && len(r.URL.Query().Get("page")) > 1 {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"results": []map[string]interface{}{{"id": 1}}, "count": total,
				"next_page": "http://" + r.Host + "/api/v2/search.json?page=2",
			})
		case "/api/v2/search/export.json":
			atomic.AddInt32(&exportCalls, 1)
			assert.Equal(t, "ticket", r.URL.Query().Get("filter[type]"))
			assert.NotContains(t, r.URL.Query().Get("query"), "type:", "export rejects type: in the query")
			start := 0
			_, _ = fmt.Sscanf(r.URL.Query().Get("page[after]"), "%d", &start)
			end := start + 100
			if end > total {
				end = total
			}
			var res []map[string]interface{}
			for id := start + 1; id <= end; id++ {
				res = append(res, map[string]interface{}{"id": id, "status": "open"})
			}
			out := map[string]interface{}{"results": res, "meta": map[string]interface{}{"has_more": end < total}}
			if end < total {
				out["links"] = map[string]interface{}{"next": fmt.Sprintf("http://%s%s?filter%%5Btype%%5D=ticket&query=x&page%%5Bafter%%5D=%d", r.Host, r.URL.Path, end)}
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/api/v2/tickets/show_many.json":
			atomic.AddInt32(&showManyCalls, 1)
			assert.Equal(t, "slas", r.URL.Query().Get("include"))
			ids := strings.Split(r.URL.Query().Get("ids"), ",")
			assert.LessOrEqual(t, len(ids), 100)
			var tickets []map[string]interface{}
			for _, id := range ids {
				tickets = append(tickets, map[string]interface{}{"id": json.Number(id), "slas": map[string]interface{}{
					"policy_metrics": []map[string]interface{}{{"metric": "first_reply_time", "stage": "active", "breach_at": "2026-12-14T12:00:00Z"}},
				}})
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"tickets": tickets})
		default:
			http.NotFound(w, r)
		}
	})
	zc := newFakeZendeskClient(t, h)

	tickets, sla, err := zc.SearchTicketsWithActiveSLA(context.Background())
	require.NoError(t, err)
	assert.Len(t, tickets, total)
	assert.Len(t, sla, total)
	assert.EqualValues(t, 13, atomic.LoadInt32(&exportCalls))
	assert.EqualValues(t, 13, atomic.LoadInt32(&showManyCalls))
}

func TestSearchTickets_UnderLimitUsesSearchSideloads(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v2/search.json", r.URL.Path)
		assert.Equal(t, "tickets(slas)", r.URL.Query().Get("include"))
		assert.True(t, strings.HasPrefix(r.URL.Query().Get("query"), "type:ticket "))
		_, _ = w.Write([]byte(`{"count":2,"results":[
			{"id":1,"slas":{"policy_metrics":[{"metric":"next_reply_time","stage":"active","breach_at":"2026-12-14T12:00:00Z"}]}},
			{"id":2}]}`))
	})
	zc := newFakeZendeskClient(t, h)
	tickets, sla, err := zc.SearchTicketsWithActiveSLA(context.Background())
	require.NoError(t, err)
	assert.Len(t, tickets, 2)
	assert.Len(t, sla, 1)
}

func TestZendeskTransport_RetriesRateLimitedRequests(t *testing.T) {
	var waits []time.Duration
	orig := rateLimitSleep
	rateLimitSleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	defer func() { rateLimitSleep = orig }()

	var calls int32
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) <= 2 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"user":{"id":5,"role":"agent"}}`))
	})
	zc := newFakeZendeskClient(t, h)
	u, err := zc.GetRequesterByID(5)
	require.NoError(t, err)
	assert.Equal(t, "agent", u.Role)
	assert.Equal(t, []time.Duration{7 * time.Second, 7 * time.Second}, waits)
}

func TestZendeskTransport_GivesUpAfterMaxRetries(t *testing.T) {
	orig := rateLimitSleep
	rateLimitSleep = func(context.Context, time.Duration) error { return nil }
	defer func() { rateLimitSleep = orig }()

	var calls int32
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	})
	zc := newFakeZendeskClient(t, h)
	_, err := zc.GetRequesterByID(5)
	assert.Error(t, err)
	assert.EqualValues(t, maxRateLimitRetries+1, atomic.LoadInt32(&calls))
}
