package services

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/TylerConlee/TicketPulse/logging"
	"github.com/TylerConlee/TicketPulse/models"
	"github.com/nukosuke/go-zendesk/zendesk"
)

const (
	TagFilterAllTags        = "all_tags"
	TagFilterConfiguredTags = "configured_tags"
	TicketFilterAllTickets  = "all_tickets"
	TicketFilterAssigned    = "assigned_tickets"
)

// searchResultLimit is the most results Zendesk's Search API returns for one
// query; asking for page 11 (at 100 per page) fails with HTTP 422. Larger
// result sets must come from the Export Search Results endpoint instead.
const searchResultLimit = 1000

// searchedTicket is a ticket from a search result, with its SLA side-load.
type searchedTicket struct {
	zendesk.Ticket
	SLAs struct {
		PolicyMetrics []SLAPolicyMetric `json:"policy_metrics"`
	} `json:"slas"`
}

// searchTickets runs a ticket search (query without "type:ticket") and returns
// every result. Up to searchResultLimit results come from the Search API with
// the requested side-loads; beyond that the Export Search Results endpoint is
// used, which has no SLA side-load, so exported reports whether the caller
// must fetch side-loads separately.
func (zc *ZendeskClient) searchTickets(ctx context.Context, query, include string) (tickets []searchedTicket, exported bool, err error) {
	params := url.Values{}
	params.Set("query", "type:ticket "+query)
	params.Set("per_page", "100")
	if include != "" {
		params.Set("include", include)
	}
	next := zc.apiURL("/api/v2/search.json?" + params.Encode())
	for page := 1; next != ""; page++ {
		var out struct {
			Results  []searchedTicket `json:"results"`
			Count    int              `json:"count"`
			NextPage string           `json:"next_page"`
		}
		if err := zc.getJSON(ctx, next, &out); err != nil {
			return nil, false, fmt.Errorf("ticket search %q: %w", query, err)
		}
		if page == 1 && out.Count > searchResultLimit {
			logging.Debug(logging.AreaZendesk, "searchTickets: %d results for %q exceeds the search limit; using export", out.Count, query)
			exp, err := zc.exportTickets(ctx, query)
			return exp, true, err
		}
		logging.Debug(logging.AreaZendesk, "searchTickets: %q page %d returned %d of %d", query, page, len(out.Results), out.Count)
		tickets = append(tickets, out.Results...)
		next = out.NextPage
	}
	return tickets, false, nil
}

// exportTickets pages through the cursor-based Export Search Results endpoint,
// which has no 1,000-result cap.
func (zc *ZendeskClient) exportTickets(ctx context.Context, query string) ([]searchedTicket, error) {
	params := url.Values{}
	params.Set("query", query)
	params.Set("filter[type]", "ticket")
	params.Set("page[size]", "100")
	next := zc.apiURL("/api/v2/search/export.json?" + params.Encode())
	var tickets []searchedTicket
	for next != "" {
		var out struct {
			Results []searchedTicket `json:"results"`
			Meta    struct {
				HasMore bool `json:"has_more"`
			} `json:"meta"`
			Links struct {
				Next string `json:"next"`
			} `json:"links"`
		}
		if err := zc.getJSON(ctx, next, &out); err != nil {
			return nil, fmt.Errorf("ticket export %q: %w", query, err)
		}
		tickets = append(tickets, out.Results...)
		next = ""
		if out.Meta.HasMore {
			next = out.Links.Next
		}
	}
	return tickets, nil
}

// ticketSLAs fetches SLA policy metrics for tickets, 100 at a time.
func (zc *ZendeskClient) ticketSLAs(ctx context.Context, ids []int64) (map[int64]SLAInfo, error) {
	out := make(map[int64]SLAInfo)
	for start := 0; start < len(ids); start += 100 {
		end := start + 100
		if end > len(ids) {
			end = len(ids)
		}
		var res struct {
			Tickets []searchedTicket `json:"tickets"`
		}
		u := zc.apiURL("/api/v2/tickets/show_many.json?include=slas&ids=" + joinIDs(ids[start:end]))
		if err := zc.getJSON(ctx, u, &res); err != nil {
			return nil, fmt.Errorf("fetching SLAs: %w", err)
		}
		for i := range res.Tickets {
			if m := res.Tickets[i].SLAs.PolicyMetrics; len(m) > 0 {
				out[res.Tickets[i].ID] = SLAInfo{PolicyMetrics: m}
			}
		}
	}
	return out, nil
}

func plainTickets(in []searchedTicket) []zendesk.Ticket {
	out := make([]zendesk.Ticket, len(in))
	for i := range in {
		out[i] = in[i].Ticket
	}
	return out
}

// SearchTicketsWithActiveSLA retrieves new and open tickets with their SLA
// policy metrics.
func (zc *ZendeskClient) SearchTicketsWithActiveSLA(ctx context.Context) ([]zendesk.Ticket, map[int64]SLAInfo, error) {
	results, exported, err := zc.searchTickets(ctx, "status<pending", "tickets(slas)")
	if err != nil {
		return nil, nil, err
	}
	tickets := plainTickets(results)
	if exported {
		ids := make([]int64, len(tickets))
		for i := range tickets {
			ids[i] = tickets[i].ID
		}
		sla, err := zc.ticketSLAs(ctx, ids)
		return tickets, sla, err
	}
	slaData := make(map[int64]SLAInfo)
	for i := range results {
		if m := results[i].SLAs.PolicyMetrics; len(m) > 0 {
			slaData[results[i].ID] = SLAInfo{PolicyMetrics: m}
		}
	}
	logging.Debug(logging.AreaZendesk, "SearchTicketsWithActiveSLA: total tickets=%d, tickets with SLA data=%d", len(tickets), len(slaData))
	return tickets, slaData, nil
}

// SearchNewOrUpdatedTickets returns tickets updated after since.
func (zc *ZendeskClient) SearchNewOrUpdatedTickets(ctx context.Context, since time.Time) ([]zendesk.Ticket, error) {
	results, _, err := zc.searchTickets(ctx, "updated>"+since.UTC().Format(time.RFC3339), "")
	return plainTickets(results), err
}

// GetTicketsAssignedToUser returns tickets assigned to userID updated after since.
func (zc *ZendeskClient) GetTicketsAssignedToUser(ctx context.Context, userID int64, since time.Time) ([]zendesk.Ticket, error) {
	results, _, err := zc.searchTickets(ctx, fmt.Sprintf("assignee_id:%d updated>%s", userID, since.UTC().Format(time.RFC3339)), "")
	return plainTickets(results), err
}

// GetUserByEmail retrieves a user from Zendesk based on their email address.
func (zc *ZendeskClient) GetUserByEmail(ctx context.Context, email string) (*zendesk.User, error) {
	params := url.Values{}
	params.Set("query", fmt.Sprintf("type:user email:%s", email))
	var result struct {
		Results []zendesk.User `json:"results"`
	}
	if err := zc.getJSON(ctx, zc.apiURL("/api/v2/search.json?"+params.Encode()), &result); err != nil {
		return nil, err
	}
	for i := range result.Results {
		if strings.EqualFold(result.Results[i].Email, email) {
			return &result.Results[i], nil
		}
	}
	return nil, fmt.Errorf("no user found with email: %s", email)
}

// GetCSATRatingsForUser returns satisfaction ratings (good or bad) received
// since the given time on tickets assigned to userID.
func (zc *ZendeskClient) GetCSATRatingsForUser(ctx context.Context, userID int64, since time.Time) ([]SatisfactionRating, error) {
	params := url.Values{}
	params.Set("score", "received")
	params.Set("start_time", fmt.Sprint(since.Unix()))
	params.Set("page[size]", "100")
	next := zc.apiURL("/api/v2/satisfaction_ratings.json?" + params.Encode())

	var out []SatisfactionRating
	for page := 0; next != "" && page < 20; page++ {
		var res struct {
			Ratings []SatisfactionRating `json:"satisfaction_ratings"`
			Meta    struct {
				HasMore bool `json:"has_more"`
			} `json:"meta"`
			Links struct {
				Next string `json:"next"`
			} `json:"links"`
		}
		if err := zc.getJSON(ctx, next, &res); err != nil {
			return nil, fmt.Errorf("fetching satisfaction ratings: %w", err)
		}
		for i := range res.Ratings {
			r := res.Ratings[i]
			if r.AssigneeID == userID && (r.Score == "good" || r.Score == "bad") {
				out = append(out, r)
			}
		}
		next = ""
		if res.Meta.HasMore {
			next = res.Links.Next
		}
	}
	return out, nil
}

// SummaryOptions configures one daily summary.
type SummaryOptions struct {
	UserEmail        string
	WorkDayStart     time.Time // only the clock time is used
	WorkDayEnd       time.Time // only the clock time is used
	Timezone         string
	WorkDays         string // JSON array of day names; empty means Monday-Friday
	TagFilterMode    string
	TicketFilterMode string
	UserTags         []string
}

// maxAwaitingChecks bounds the per-summary comment lookups used to find
// tickets where the customer spoke last.
const maxAwaitingChecks = 50

// DailySummary is the content of one agent's summary.
type DailySummary struct {
	AgentName      string
	Since          time.Time
	Updated        []zendesk.Ticket // tickets updated since the previous work day ended
	AwaitingReply  []zendesk.Ticket // the customer has the last public word
	AwaitingCapped bool             // more tickets were updated than were checked
	WithActiveSLA  []zendesk.Ticket
	SLAData        map[int64]SLAInfo
	CSAT           []SatisfactionRating
	Subdomain      string
}

// GenerateDailySummary builds an agent's daily summary and sends it as a Slack
// DM. It returns the plain-text version.
func (zc *ZendeskClient) GenerateDailySummary(ctx context.Context, slackService *SlackService, opts *SummaryOptions) (string, error) {
	zendeskUser, err := zc.GetUserByEmail(ctx, opts.UserEmail)
	if err != nil {
		return "", fmt.Errorf("failed to get Zendesk user by email: %w", err)
	}

	since, err := previousWorkDayEnd(time.Now(), opts)
	if err != nil {
		return "", fmt.Errorf("failed to calculate previous work day end: %w", err)
	}

	var tickets []zendesk.Ticket
	if opts.TicketFilterMode == TicketFilterAllTickets {
		tickets, err = zc.SearchNewOrUpdatedTickets(ctx, since)
	} else {
		tickets, err = zc.GetTicketsAssignedToUser(ctx, zendeskUser.ID, since)
	}
	if err != nil {
		return "", fmt.Errorf("failed to get tickets: %w", err)
	}
	if opts.TagFilterMode == TagFilterConfiguredTags && len(opts.UserTags) > 0 {
		tickets = filterTicketsByTags(tickets, opts.UserTags)
	}

	slaData, ok := LatestSLAData(slaDataMaxAge)
	if !ok {
		if _, slaData, err = zc.SearchTicketsWithActiveSLA(ctx); err != nil {
			return "", fmt.Errorf("failed to get SLA data: %w", err)
		}
	}

	csat, err := zc.GetCSATRatingsForUser(ctx, zendeskUser.ID, since)
	if err != nil {
		return "", fmt.Errorf("failed to get CSAT ratings: %w", err)
	}

	awaiting, capped := zc.awaitingReply(ctx, tickets)
	summary := &DailySummary{
		AgentName:      zendeskUser.Name,
		Since:          since,
		Updated:        tickets,
		AwaitingReply:  awaiting,
		AwaitingCapped: capped,
		WithActiveSLA:  filterTicketsWithActiveSLA(tickets, slaData),
		SLAData:        slaData,
		CSAT:           csat,
		Subdomain:      zc.Subdomain,
	}
	text := compileSummaryMessage(summary)

	user, err := models.GetUserByEmail(zc.DB, opts.UserEmail)
	if err != nil {
		return text, fmt.Errorf("failed to get Slack user ID: %w", err)
	}
	if !user.SlackUserID.Valid || user.SlackUserID.String == "" {
		return text, fmt.Errorf("slack user ID is not set for user: %s", opts.UserEmail)
	}
	if err := sendSlackDM(slackService, user.SlackUserID.String, summary); err != nil {
		return text, fmt.Errorf("failed to send Slack DM: %w", err)
	}
	return text, nil
}

// awaitingReply returns the unsolved tickets whose latest public comment is
// from the customer, checking at most maxAwaitingChecks tickets.
func (zc *ZendeskClient) awaitingReply(ctx context.Context, tickets []zendesk.Ticket) ([]zendesk.Ticket, bool) {
	var ids []int64
	byID := map[int64]zendesk.Ticket{}
	capped := false
	for i := range tickets {
		t := tickets[i]
		if t.Status == "solved" || t.Status == "closed" {
			continue
		}
		if len(ids) == maxAwaitingChecks {
			capped = true
			break
		}
		ids = append(ids, t.ID)
		byID[t.ID] = t
	}
	if len(ids) == 0 {
		return nil, false
	}
	infos := NewCommentFetcher(zc, 4).FetchBatch(ctx, ids)
	var out []zendesk.Ticket
	for _, id := range ids {
		if info, ok := infos[id]; ok && info.Error == nil && info.IsEndUser {
			out = append(out, byID[id])
		}
	}
	return out, capped
}

// workDaySet parses the stored JSON list of day names. Empty or invalid input
// means Monday to Friday.
func workDaySet(raw string) map[time.Weekday]bool {
	names := map[string]time.Weekday{}
	for d := time.Sunday; d <= time.Saturday; d++ {
		names[d.String()] = d
	}
	set := map[time.Weekday]bool{}
	var days []string
	if err := json.Unmarshal([]byte(raw), &days); err == nil {
		for _, d := range days {
			if wd, ok := names[d]; ok {
				set[wd] = true
			}
		}
	}
	if len(set) == 0 {
		for d := time.Monday; d <= time.Friday; d++ {
			set[d] = true
		}
	}
	return set
}

// previousWorkDayEnd returns when the agent's most recent completed work day
// ended, as of now: the work-day end time on the latest work day whose end
// is not after now. Days off (weekends by default) are skipped, so Monday's
// summary covers everything since Friday evening.
func previousWorkDayEnd(now time.Time, opts *SummaryOptions) (time.Time, error) {
	loc, err := time.LoadLocation(opts.Timezone)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid timezone: %w", err)
	}
	days := workDaySet(opts.WorkDays)
	local := now.In(loc)
	for back := 0; back <= 14; back++ {
		d := local.AddDate(0, 0, -back)
		end := time.Date(d.Year(), d.Month(), d.Day(), opts.WorkDayEnd.Hour(), opts.WorkDayEnd.Minute(), 0, 0, loc)
		if days[d.Weekday()] && !end.After(local) {
			return end, nil
		}
	}
	return local.AddDate(0, 0, -1), nil
}

// filterTicketsByTags filters tickets to include only those with matching tags
func filterTicketsByTags(tickets []zendesk.Ticket, userTags []string) []zendesk.Ticket {
	var filteredTickets []zendesk.Ticket
	tagMap := make(map[string]bool)
	for _, tag := range userTags {
		tagMap[tag] = true
	}

	for i := range tickets {
		ticket := &tickets[i]
		for _, ticketTag := range ticket.Tags {
			if tagMap[ticketTag] {
				filteredTickets = append(filteredTickets, *ticket)
				break
			}
		}
	}

	return filteredTickets
}

// filterTicketsWithActiveSLA filters tickets to include only those with active SLA policies.
func filterTicketsWithActiveSLA(tickets []zendesk.Ticket, slaData map[int64]SLAInfo) []zendesk.Ticket {
	var activeSLATickets []zendesk.Ticket

	for i := range tickets {
		ticket := &tickets[i]
		if slaInfo, exists := slaData[ticket.ID]; exists {
			// Check if any of the SLA metrics for the ticket are active
			for _, metric := range slaInfo.PolicyMetrics {
				if metric.Stage == "active" {
					activeSLATickets = append(activeSLATickets, *ticket)
					break // No need to check further if we found an active SLA
				}
			}
		}
	}

	return activeSLATickets
}

func compileSummaryMessage(sum *DailySummary) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Hello %s! Here's your Daily Summary for %s:\n\n", sum.AgentName, time.Now().In(sum.Since.Location()).Format("January 2, 2006"))
	fmt.Fprintf(&sb, "%d tickets were updated since %s.\n", len(sum.Updated), sum.Since.Format("Mon Jan 2 15:04 MST"))

	if len(sum.AwaitingReply) > 0 {
		fmt.Fprintf(&sb, "\n%d tickets are waiting on your reply:\n", len(sum.AwaitingReply))
		for i := range sum.AwaitingReply {
			t := &sum.AwaitingReply[i]
			fmt.Fprintf(&sb, "- #%d %s\n", t.ID, t.Subject)
		}
	} else {
		sb.WriteString("\nNo tickets are waiting on your reply.\n")
	}

	if len(sum.WithActiveSLA) > 0 {
		fmt.Fprintf(&sb, "\n%d of them have active SLAs:\n", len(sum.WithActiveSLA))
		for i := range sum.WithActiveSLA {
			t := &sum.WithActiveSLA[i]
			fmt.Fprintf(&sb, "- #%d %s (%s)\n", t.ID, t.Subject, GetSLALabel(t, sum.SLAData, time.Now()))
		}
	} else {
		sb.WriteString("\nNo open tickets with active SLAs.\n")
	}

	if len(sum.CSAT) > 0 {
		fmt.Fprintf(&sb, "\nYou received %d satisfaction ratings:\n", len(sum.CSAT))
		for _, r := range sum.CSAT {
			fmt.Fprintf(&sb, "- %s on #%d: %s\n", r.Score, r.TicketID, r.Comment)
		}
	} else {
		sb.WriteString("\nNo new satisfaction ratings since the end of your previous work day.\n")
	}
	return sb.String()
}

func truncateDescription(desc string, wordCount int) string {
	words := strings.Fields(desc)
	if len(words) > wordCount {
		return strings.Join(words[:wordCount], " ") + "..."
	}
	return desc
}
