package middlewares

// Regression tests for the SSE server: a stalled or departed browser tab must
// never block NotifyAll (which the poller calls every cycle), and streams must
// outlive the server-wide WriteTimeout.

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// http.Server.WriteTimeout (15s in main.go) must not cut the SSE stream.
// (Scaled down: 300ms timeout instead of 15s.)
func TestSSE_DeliversEventsAfterServerWriteTimeout(t *testing.T) {
	sse := NewSSEServer()
	srv := httptest.NewUnstartedServer(sse)
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	// Seed a cached status so the handler flushes headers immediately.
	sse.NotifyAll(`{"event":"connection-status","data":{"service":"zendesk","status":"connected"}}`)
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	lines := make(chan string, 10)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "data:") {
				lines <- sc.Text()
			}
		}
		close(lines)
	}()

	select {
	case <-lines: // initial status
	case <-time.After(time.Second):
		t.Fatal("no initial status")
	}
	time.Sleep(600 * time.Millisecond) // past the write deadline
	go sse.NotifyAll(`{"event":"board-update"}`)

	select {
	case l, ok := <-lines:
		if !ok {
			t.Fatal("stream closed: event after WriteTimeout was not delivered")
		}
		t.Logf("received: %s", l)
	case <-time.After(2 * time.Second):
		t.Fatal("event sent after WriteTimeout never reached the browser")
	}
}

// A client that has stopped reading (disconnecting tab, slow network) must not
// block NotifyAll, and with it the Zendesk polling loop, which calls NotifyAll
// on every cycle.
func TestSSE_SlowClientDoesNotBlockNotifyAll(t *testing.T) {
	sse := NewSSEServer()
	srv := httptest.NewServer(sse)
	defer srv.Close()

	// A client that connects and then never reads (tiny receive window).
	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(1024)
	}
	_, _ = conn.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"))
	time.Sleep(100 * time.Millisecond)

	big := `{"event":"board-update","data":"` + strings.Repeat("x", 64*1024) + `"}`
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan int)
	go func() {
		n := 0
		for i := 0; i < 200 && ctx.Err() == nil; i++ {
			sse.NotifyAll(big)
			n++
		}
		done <- n
	}()
	select {
	case n := <-done:
		t.Logf("NotifyAll returned for all %d messages", n)
	case <-ctx.Done():
		t.Fatal("NotifyAll blocked behind a client that stopped reading; the poller would hang here")
	}
}

// A client whose handler has left its read loop (request cancelled) must not
// deadlock NotifyAll against the handler's deferred cleanup. Simulated by
// registering a client channel that nobody reads.
func TestSSE_DisconnectedClientDoesNotDeadlockNotifyAll(t *testing.T) {
	sse := NewSSEServer()
	orphan := make(chan string) // handler has exited its select loop
	sse.mu.Lock()
	sse.Clients[orphan] = true
	sse.mu.Unlock()

	done := make(chan struct{})
	go func() { sse.NotifyAll("hello"); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("NotifyAll deadlocked on a client that is no longer reading")
	}
}

func TestSSE_DeliversMessagesToConnectedClient(t *testing.T) {
	sse := NewSSEServer()
	sse.NotifyAll(`{"event":"connection-status","data":{"service":"slack","status":"connected"}}`)
	srv := httptest.NewServer(sse)
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	sc := bufio.NewScanner(resp.Body)
	next := func() string {
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "data:") {
				return sc.Text()
			}
		}
		return ""
	}
	if first := next(); !strings.Contains(first, `"slack"`) {
		t.Fatalf("initial status missing, got %q", first)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		sse.NotifyAll("hello (info)")
	}()
	if got := next(); got != "data: hello (info)" {
		t.Fatalf("got %q", got)
	}
}
