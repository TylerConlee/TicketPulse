package handlers

// zendeskLoginRedirectURL is the redirect URL to register on the Zendesk OAuth
// client for "Sign in with Zendesk".
func zendeskLoginRedirectURL() string {
	return baseURL + "/auth/zendesk/callback"
}
