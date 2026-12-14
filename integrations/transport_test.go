package integrations

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecordingTransport(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
	defer srv.Close()
	reg := NewRegistry()
	client := &http.Client{Transport: RecordingTransport(reg, "zendesk", nil)}

	get := func() {
		resp, err := client.Get(srv.URL + "/api/v2/tickets/1.json")
		require.NoError(t, err)
		_ = resp.Body.Close()
	}
	get()
	assert.True(t, reg.Calls("zendesk").Healthy())

	status = http.StatusNotFound // a deleted ticket: a normal answer
	get()
	assert.Equal(t, int64(0), reg.Calls("zendesk").Failures)

	status = http.StatusUnauthorized
	get()
	st := reg.Calls("zendesk")
	assert.Equal(t, int64(1), st.Failures)
	assert.Contains(t, st.LastError, "GET /api/v2/tickets/1.json returned 401")

	srv.Close()
	_, err := client.Get(srv.URL + "/x")
	require.Error(t, err)
	assert.Equal(t, int64(2), reg.Calls("zendesk").Failures)
}

func TestSlackRecordingTransport(t *testing.T) {
	body := `{"ok":true,"channels":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	reg := NewRegistry()
	client := &http.Client{Transport: SlackRecordingTransport(reg, "slack", nil)}

	call := func(method string) string {
		resp, err := client.Post(srv.URL+"/api/"+method, "application/x-www-form-urlencoded", nil)
		require.NoError(t, err)
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return string(b)
	}

	assert.Equal(t, body, call("conversations.list"), "the client still gets the full body")
	assert.Equal(t, int64(1), reg.Calls("slack").Calls)
	assert.True(t, reg.Calls("slack").Healthy())

	body = `{"ok":false,"error":"users_not_found"}` // someone without Slack: normal
	call("users.lookupByEmail")
	assert.Equal(t, int64(0), reg.Calls("slack").Failures)

	body = `{"ok":false,"error":"invalid_auth"}`
	call("chat.postMessage")
	st := reg.Calls("slack")
	assert.Equal(t, int64(1), st.Failures)
	assert.Equal(t, "chat.postMessage: invalid_auth", st.LastError)
	assert.Equal(t, int64(3), st.Calls, "each response is recorded once, even though it was read and closed")
}
