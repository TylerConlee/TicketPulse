package integrations

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fake struct {
	id, name   string
	required   bool
	configured bool
	caps       []Capability
	testErr    error
}

func (f *fake) ID() string                 { return f.id }
func (f *fake) Name() string               { return f.name }
func (f *fake) Kind() Kind                 { return KindCRM }
func (f *fake) Required() bool             { return f.required }
func (f *fake) Configured() bool           { return f.configured }
func (f *fake) Capabilities() []Capability { return f.caps }
func (f *fake) Writes() []string           { return nil }
func (f *fake) FieldObjects() []string     { return nil }
func (f *fake) SettingsURL() string        { return "/admin/x" }
func (f *fake) GuideURL() string           { return "" }
func (f *fake) Test(context.Context) (string, error) {
	if f.testErr != nil {
		return "", f.testErr
	}
	return "Signed in as bot", nil
}
func (f *fake) FieldCatalog(context.Context, string) ([]FieldDef, error) { return nil, ErrNoFields }

func TestListOrdersRequiredFirst(t *testing.T) {
	r := NewRegistry()
	r.Register(&fake{id: "hubspot", name: "HubSpot"})
	r.Register(&fake{id: "zendesk", name: "Zendesk", required: true})
	r.Register(&fake{id: "slack", name: "Slack", required: true})
	var names []string
	for _, in := range r.List() {
		names = append(names, in.Name())
	}
	assert.Equal(t, []string{"Slack", "Zendesk", "HubSpot"}, names)
}

func TestProviderMatchesCapabilityNotVendor(t *testing.T) {
	r := NewRegistry()
	r.Register(&fake{id: "salesforce", name: "Salesforce", caps: []Capability{AccountsRead}})
	assert.False(t, r.Has(AccountsRead), "not configured yet")

	r.Register(&fake{id: "hubspot", name: "HubSpot", configured: true, caps: []Capability{AccountsRead}})
	p, ok := r.Provider(AccountsRead)
	require.True(t, ok)
	assert.Equal(t, "hubspot", p.ID())
	assert.False(t, r.Has(MessagesPost))
}

func TestRecordCallAndTests(t *testing.T) {
	r := NewRegistry()
	r.RecordCall("zendesk", nil)
	r.RecordCall("zendesk", errors.New("401 invalid_token"))
	st := r.Calls("zendesk")
	assert.Equal(t, int64(2), st.Calls)
	assert.Equal(t, int64(1), st.Failures)
	assert.False(t, st.Healthy())
	r.RecordCall("zendesk", nil)
	st = r.Calls("zendesk")
	assert.True(t, st.Healthy())
	assert.Equal(t, "401 invalid_token", st.LastError)

	f := &fake{id: "slack", name: "Slack", configured: true}
	r.Register(f)
	res, err := r.RunTest(context.Background(), "slack")
	require.NoError(t, err)
	assert.True(t, res.OK)
	assert.Equal(t, "Signed in as bot", res.Detail)

	f.testErr = errors.New("invalid_auth")
	res, _ = r.RunTest(context.Background(), "slack")
	assert.False(t, res.OK)
	assert.Equal(t, "invalid_auth", res.Detail)
	last := r.LastTest("slack")
	require.NotNil(t, last)
	assert.False(t, last.OK)
	assert.Nil(t, r.LastTest("zendesk"))

	_, err = r.RunTest(context.Background(), "nope")
	assert.Error(t, err)
}
