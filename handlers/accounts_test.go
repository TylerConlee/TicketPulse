package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/testutil"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/require"
)

func postForm(path string, vars map[string]string, form url.Values) *http.Request {
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return mux.SetURLVars(req, vars)
}

func TestAccountWatchHandler_CheckboxWithHiddenDefault(t *testing.T) {
	database := testutil.SetupTestDB()
	defer func() { _ = database.Close() }()
	h := NewAppHandler(database, nil, nil)
	ctx := context.Background()
	require.NoError(t, models.UpsertCSOrgs(ctx, database, []models.CSOrg{{OrgID: 7, Name: "Acme"}}))

	// Browser sends the hidden "false" first, then the checked box's "true".
	rec := httptest.NewRecorder()
	h.AccountWatchHandler(rec, postForm("/accounts/7/watch", map[string]string{"id": "7"},
		url.Values{"watched": {"false", "true"}, "channel_id": {"C1"}, "channel_name": {"acme"}}))
	require.Equal(t, http.StatusSeeOther, rec.Code)
	acct, err := models.GetCSAccount(ctx, database, 7)
	require.NoError(t, err)
	require.True(t, acct.Watched)
	require.Equal(t, "C1", acct.WatchChannelID)

	// Unchecked: only the hidden "false" is sent.
	h.AccountWatchHandler(httptest.NewRecorder(), postForm("/accounts/7/watch", map[string]string{"id": "7"}, url.Values{"watched": {"false"}}))
	acct, _ = models.GetCSAccount(ctx, database, 7)
	require.False(t, acct.Watched)
}

func TestAlertPreview_RejectsUnsafeRules(t *testing.T) {
	database := testutil.SetupTestDB()
	defer func() { _ = database.Close() }()
	h := NewAppHandler(database, nil, nil)

	for name, form := range map[string]url.Values{
		"no tag, no conditions": {"any_tag": {"true"}},
		"empty tag":             {"tag": {""}},
	} {
		rec := httptest.NewRecorder()
		h.AlertPreviewHandler(rec, postForm("/alerts/preview", nil, form))
		require.Equal(t, http.StatusBadRequest, rec.Code, name)
	}

	c := conditionsFromForm(postForm("/alerts/add", nil, url.Values{
		"cond_org": {"77|Acme", "77|Acme", "bad"}, "cond_priority": {"urgent", "bogus"},
		"cond_group": {"5|Tier 2"}, "cond_field": {"900|Plan"}, "cond_field_value": {"Enterprise"},
	}))
	require.Equal(t, []int64{77}, c.OrgIDs, "deduplicated, invalid dropped")
	require.Equal(t, []string{"urgent"}, c.Priorities, "unknown values dropped")
	require.Equal(t, "Org: Acme · Priority: urgent · Group: Tier 2 · Plan = Enterprise", c.Summary())
}
