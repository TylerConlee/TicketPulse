package middlewares

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// clientBuffer is how many undelivered messages a slow client may queue before
// new messages to it are dropped. Dropping keeps NotifyAll non-blocking.
const clientBuffer = 32

type SSEServer struct {
	Clients          map[chan string]bool
	mu               sync.Mutex
	ConnectionStatus map[string]map[string]string // Store status of services
}

func NewSSEServer() *SSEServer {
	return &SSEServer{
		Clients:          make(map[chan string]bool),
		ConnectionStatus: make(map[string]map[string]string),
	}
}

func (s *SSEServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	// SSE streams are long-lived: opt out of the server-wide WriteTimeout.
	_ = rc.SetWriteDeadline(time.Time{})

	notificationChan := make(chan string, clientBuffer)
	s.mu.Lock()
	s.Clients[notificationChan] = true
	initial := make([][]byte, 0, len(s.ConnectionStatus))
	for service, statusData := range s.ConnectionStatus {
		msg, _ := json.Marshal(map[string]interface{}{"event": "connection-status", "service": service, "data": statusData})
		initial = append(initial, msg)
	}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.Clients, notificationChan)
		s.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	for _, m := range initial { // network writes happen outside the lock
		_, _ = fmt.Fprintf(w, "data: %s\n\n", m)
	}
	if err := rc.Flush(); err != nil {
		return
	}

	heartbeat := time.NewTicker(25 * time.Second) // keeps proxies from idling the stream out
	defer heartbeat.Stop()
	for {
		select {
		case msg := <-notificationChan:
			if _, err := fmt.Fprintf(w, "data: %s\n\n", msg); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}

// NotifyAll broadcasts to every client without blocking: a client whose buffer
// is full misses the message rather than stalling the caller (the poller).
func (s *SSEServer) NotifyAll(message string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var msgData map[string]interface{}
	if err := json.Unmarshal([]byte(message), &msgData); err == nil {
		if event, ok := msgData["event"].(string); ok && event == "connection-status" {
			data, okData := msgData["data"].(map[string]interface{})
			service, okService := data["service"].(string)
			if okData && okService {
				statusMap := make(map[string]string)
				for k, v := range data {
					statusMap[k] = fmt.Sprintf("%v", v)
				}
				s.ConnectionStatus[service] = statusMap
			}
		}
	}

	for client := range s.Clients {
		select {
		case client <- message:
		default: // slow or departed client: drop
		}
	}
}
