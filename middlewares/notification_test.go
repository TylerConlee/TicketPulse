package middlewares

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func resetNotifications() {
	notificationsMutex.Lock()
	globalNotifications = nil
	notificationsMutex.Unlock()
}

func TestAddGlobalNotification_IsCapped(t *testing.T) {
	resetNotifications()
	defer resetNotifications()
	for i := 0; i < maxNotifications*3; i++ {
		AddGlobalNotification(nil, "Poll", fmt.Sprintf("cycle %d", i), "info")
	}
	var got []Notification
	h := NotificationMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = GetNotificationsFromContext(r)
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	if len(got) != maxNotifications {
		t.Fatalf("len = %d, want %d", len(got), maxNotifications)
	}
	if want := fmt.Sprintf("cycle %d", maxNotifications*3-1); got[len(got)-1].Message != want {
		t.Fatalf("newest = %q, want %q", got[len(got)-1].Message, want)
	}
}

// A stalled SSE client must not hold the notifications lock that every page
// load takes.
func TestAddGlobalNotification_DoesNotBlockPageLoads(t *testing.T) {
	resetNotifications()
	defer resetNotifications()
	sse := NewSSEServer()
	stalled := make(chan string) // never read
	sse.mu.Lock()
	sse.Clients[stalled] = true
	sse.mu.Unlock()

	go AddGlobalNotification(sse, "Poll", "x", "info")
	done := make(chan struct{})
	go func() {
		NotificationMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).
			ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("page load blocked behind an SSE broadcast")
	}
}
