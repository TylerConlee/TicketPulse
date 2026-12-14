package handlers

// Deleting a user must end their session, even though the cookie lives 7 days.

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/stretchr/testify/require"
)

func TestAuthMiddlewareWithDB_RejectsDeletedUser(t *testing.T) {
	database := setupHandlersTestDB(t)
	require.NoError(t, models.CreateUser(database, "leaver@acme.test", "Leaver", models.AgentRole, false))
	u, err := models.GetUserByEmail(database, "leaver@acme.test")
	require.NoError(t, err)

	// Log in: issue a real session cookie.
	login := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	s, _ := store.Get(login, "session-name")
	s.Values["user_id"] = u.ID
	require.NoError(t, s.Save(login, rec))
	cookie := rec.Result().Cookies()[0]

	// Admin deletes the user.
	require.NoError(t, models.DeleteUserByID(database, u.ID))

	reached := false
	h := AuthMiddlewareWithDB(database)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true }))
	req := httptest.NewRequest("GET", "/board/data", nil)
	req.AddCookie(cookie)
	h.ServeHTTP(httptest.NewRecorder(), req)
	require.False(t, reached, "a deleted user's cookie (valid for 7 days) must not reach protected handlers")
}

func TestAuthMiddlewareWithDB_AllowsExistingUser(t *testing.T) {
	database := setupHandlersTestDB(t)
	require.NoError(t, models.CreateUser(database, "stayer@acme.test", "Stayer", models.AgentRole, false))
	u, err := models.GetUserByEmail(database, "stayer@acme.test")
	require.NoError(t, err)

	login := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	s, _ := store.Get(login, "session-name")
	s.Values["user_id"] = u.ID
	require.NoError(t, s.Save(login, rec))

	var gotID int
	h := AuthMiddlewareWithDB(database)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotID, _ = GetUserIDFromContext(r.Context())
	}))
	req := httptest.NewRequest("GET", "/dashboard", nil)
	req.AddCookie(rec.Result().Cookies()[0])
	h.ServeHTTP(httptest.NewRecorder(), req)
	require.Equal(t, u.ID, gotID)
}
