package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
	"github.com/TylerConlee/TicketPulse/integrations"
	"github.com/TylerConlee/TicketPulse/logging"
	"github.com/TylerConlee/TicketPulse/middlewares"
	"github.com/TylerConlee/TicketPulse/models"
	"github.com/nukosuke/go-zendesk/zendesk"
	"github.com/slack-go/slack"
	"github.com/slack-go/slack/socketmode"
)

type SlackService struct {
	client        *slack.Client
	ready         bool
	sseServer     *middlewares.SSEServer
	DB            db.Database
	ZendeskClient *ZendeskClient

	channelsMu sync.RWMutex
	channels   []slack.Channel

	// Socket Mode connection state, shown on the Integrations page.
	socketMu        sync.Mutex
	socketConnected bool
	socketDetail    string
	socketChangedAt time.Time
}

// SlackMessage represents a Slack Block Kit message payload.
type SlackMessage struct {
	Channel string  `json:"channel"`
	Blocks  []Block `json:"blocks"`
}

// Block represents a single block in the Block Kit message.
type Block struct {
	Type   string  `json:"type"`
	Text   *Text   `json:"text,omitempty"`
	Fields []Text  `json:"fields,omitempty"`
	Action *Action `json:"accessory,omitempty"`
}

// Text represents text in a Block Kit block.
type Text struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Action represents an interactive element in a Block Kit block.
type Action struct {
	Type  string `json:"type"`
	Text  Text   `json:"text"`
	Style string `json:"style"`
	Value string `json:"value"`
}

func NewSlackService(db db.Database, sseServer *middlewares.SSEServer) (*SlackService, error) {
	broadcastStatusUpdates(sseServer, "slack", "polling", "Connecting to Slack...")
	botToken, err := models.GetConfiguration(db, "slack_bot_token")
	if err != nil || botToken == "" {
		broadcastStatusUpdates(sseServer, "slack", "error", "Bot token not yet configured")
		return nil, fmt.Errorf("slack bot token not configured")
	}

	appToken, err := models.GetConfiguration(db, "slack_app_token")
	if err != nil || appToken == "" {
		broadcastStatusUpdates(sseServer, "slack", "error", "App token not yet configured")
		return nil, fmt.Errorf("slack app token not configured")
	}

	slackDebug := os.Getenv("SLACK_DEBUG") == "true"
	client := slack.New(
		botToken,
		slack.OptionDebug(slackDebug),
		slack.OptionAppLevelToken(appToken),
		slack.OptionHTTPClient(slackHTTPClient()),
	)
	broadcastStatusUpdates(sseServer, "slack", "connected", "")

	svc := &SlackService{
		client:    client,
		ready:     true,
		sseServer: sseServer,
		DB:        db,
	}
	channels, err := svc.fetchChannels(context.Background())
	if err != nil {
		return nil, err
	}
	svc.channels = channels
	return svc, nil
}

// fetchChannels lists every public and private channel the bot can see.
func (s *SlackService) fetchChannels(ctx context.Context) ([]slack.Channel, error) {
	params := &slack.GetConversationsParameters{
		ExcludeArchived: true,
		Types:           []string{"public_channel", "private_channel"},
		Limit:           200,
	}
	var all []slack.Channel
	for {
		channels, nextCursor, err := s.client.GetConversationsContext(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("failed to get Slack conversations: %w", err)
		}
		all = append(all, channels...)
		if nextCursor == "" {
			return all, nil
		}
		params.Cursor = nextCursor
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second): // conversations.list is a Tier 2 method
		}
	}
}

// RefreshChannels re-reads the channel list so channels created or joined
// after startup show up in the alert and account settings.
func (s *SlackService) RefreshChannels(ctx context.Context) error {
	channels, err := s.fetchChannels(ctx)
	if err != nil {
		return err
	}
	s.channelsMu.Lock()
	s.channels = channels
	s.channelsMu.Unlock()
	return nil
}

// IsReady checks if the Slack service is ready
func (s *SlackService) IsReady() bool {
	return s.ready
}

func (s *SlackService) GetConversations() ([]slack.Channel, error) {
	s.channelsMu.RLock()
	defer s.channelsMu.RUnlock()
	return append([]slack.Channel(nil), s.channels...), nil
}

// StartSocketMode keeps a Socket Mode connection running until ctx ends. If the
// connection exits (network loss, revoked token), it reconnects with backoff
// using a fresh client, so Acknowledge buttons keep working.
func (s *SlackService) StartSocketMode(ctx context.Context) {
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		started := time.Now()
		s.runSocketMode(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > 10*time.Minute {
			backoff = 5 * time.Second // it was healthy for a while
		}
		log.Printf("Socket mode: connection ended; reconnecting in %s", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 5*time.Minute {
			backoff *= 2
		}
	}
}

func (s *SlackService) runSocketMode(ctx context.Context) {
	slackDebug := os.Getenv("SLACK_DEBUG") == "true"
	sm := socketmode.New(s.client, socketmode.OptionDebug(slackDebug))
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-runCtx.Done():
				return
			case evt, ok := <-sm.Events:
				if !ok {
					return
				}
				s.handleSocketEvent(sm, &evt)
			}
		}
	}()

	if err := sm.RunContext(runCtx); err != nil && ctx.Err() == nil {
		log.Printf("Socket mode: RunContext exited with error: %v", err)
		s.setSocketState(false, "connection ended ("+err.Error()+"); reconnecting")
	} else if ctx.Err() == nil {
		s.setSocketState(false, "connection ended; reconnecting")
	}
	cancel()
	<-done
}

// handleSocketEvent handles one Socket Mode event. A panic is contained to the
// event, so one bad payload can't stop later button clicks from being handled.
func (s *SlackService) handleSocketEvent(sm *socketmode.Client, evt *socketmode.Event) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("PANIC in socket mode event handler: %v", r)
		}
	}()
	logging.Debug(logging.AreaSlack, "Socket mode event: type=%s dataType=%T", evt.Type, evt.Data)
	switch evt.Type {
	case socketmode.EventTypeConnected:
		integrations.Default.RecordCall(SlackIntegrationID, nil)
		s.setSocketState(true, "")
	case socketmode.EventTypeConnectionError, socketmode.EventTypeInvalidAuth,
		socketmode.EventTypeIncomingError, socketmode.EventTypeErrorBadMessage:
		msg := fmt.Sprintf("Socket Mode %s: %v", evt.Type, evt.Data)
		integrations.Default.RecordCall(SlackIntegrationID, errors.New(msg))
		s.setSocketState(false, msg)
	case socketmode.EventTypeDisconnect:
		s.setSocketState(false, "disconnected; reconnecting")
	}
	if evt.Type != socketmode.EventTypeInteractive {
		return
	}
	if evt.Request != nil {
		sm.Ack(*evt.Request)
	}
	callback, ok := evt.Data.(slack.InteractionCallback)
	if !ok || callback.Type != slack.InteractionTypeBlockActions || len(callback.ActionCallback.BlockActions) == 0 {
		return
	}
	action := callback.ActionCallback.BlockActions[0]
	logging.Debug(logging.AreaSlack, "Socket mode: block action actionID=%s value=%s", action.ActionID, action.Value)
	if action.ActionID == "acknowledge" {
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("PANIC in acknowledge handler: %v", r)
				}
			}()
			s.HandleAcknowledge(&callback)
		}()
	}
}

func (s *SlackService) HandleAcknowledge(callback *slack.InteractionCallback) {
	now := models.Now()
	slackUserID := callback.User.ID

	// Parse the ticket ID from the button value (format: "acknowledge_{ticketID}")
	var ticketID int64
	if len(callback.ActionCallback.BlockActions) > 0 {
		value := callback.ActionCallback.BlockActions[0].Value
		if parts := strings.SplitN(value, "_", 2); len(parts) == 2 {
			if id, err := strconv.ParseInt(parts[1], 10, 64); err == nil {
				ticketID = id
			}
		}
	}

	// Build the updated Slack message: keep all blocks except the action block
	var newBlocks []slack.Block
	for _, block := range callback.Message.Blocks.BlockSet {
		if _, ok := block.(*slack.ActionBlock); !ok {
			newBlocks = append(newBlocks, block)
		}
	}

	ackText := fmt.Sprintf("Ticket acknowledged by <@%s> at %s", slackUserID, now.Format(time.RFC1123))
	newBlocks = append(newBlocks, slack.NewContextBlock("acknowledged-footer",
		slack.NewTextBlockObject("mrkdwn", ackText, false, false),
	))

	// Attempt Zendesk operations if we have the required dependencies
	var zendeskErrors []string
	if ticketID > 0 && s.ZendeskClient != nil {
		userInfo, err := s.GetSlackUserInfo(slackUserID)
		if err != nil {
			log.Printf("HandleAcknowledge: failed to look up Slack user %s: %v", slackUserID, err)
			zendeskErrors = append(zendeskErrors, "could not resolve Slack user email")
		} else {
			// Look up the Zendesk user by email to get their Zendesk user ID
			zdUser, err := s.ZendeskClient.GetUserByEmail(context.Background(), userInfo.Email)
			if err != nil {
				log.Printf("HandleAcknowledge: failed to find Zendesk user for %s: %v", userInfo.Email, err)
				zendeskErrors = append(zendeskErrors, "Zendesk user not found")
			} else {
				if err := s.ZendeskClient.AssignTicket(ticketID, zdUser.ID); err != nil {
					log.Printf("HandleAcknowledge: failed to assign ticket %d: %v", ticketID, err)
					zendeskErrors = append(zendeskErrors, "ticket assignment failed")
				}
			}

			// Look up alert type from the database for the internal note
			alertType := "alert"
			if alertLog, err := models.GetMostRecentAlertLogByTicketID(s.DB, ticketID); err == nil {
				alertType = alertLog.AlertType
			}

			noteBody := fmt.Sprintf("%s has acknowledged a TicketPulse alert for %s at %s",
				userInfo.RealName, alertType, now.Format("Jan 2, 2006 15:04 UTC"))
			if err := s.ZendeskClient.AddInternalNote(ticketID, noteBody); err != nil {
				log.Printf("HandleAcknowledge: failed to add internal note to ticket %d: %v", ticketID, err)
				zendeskErrors = append(zendeskErrors, "internal note failed")
			}
		}
	}

	// If any Zendesk operations failed, add a warning block
	if len(zendeskErrors) > 0 {
		warningText := fmt.Sprintf(":warning: Zendesk update incomplete: %s", strings.Join(zendeskErrors, ", "))
		newBlocks = append(newBlocks, slack.NewContextBlock("zendesk-warning",
			slack.NewTextBlockObject("mrkdwn", warningText, false, false),
		))
	}

	_, _, _, updateErr := s.client.UpdateMessage(callback.Channel.ID, callback.Message.Timestamp, slack.MsgOptionBlocks(newBlocks...))
	if updateErr != nil {
		log.Printf("Failed to update message in channel %s at %s: %v", callback.Channel.ID, callback.Message.Timestamp, updateErr)
	}

	// Record acknowledgment in the database
	if ticketID > 0 && s.DB != nil {
		ackEntry := models.AcknowledgmentLog{
			TicketID:      ticketID,
			SlackUserID:   slackUserID,
			SlackUserName: callback.User.Name,
		}
		if alertLog, err := models.GetMostRecentAlertLogByTicketID(s.DB, ticketID); err == nil {
			ackEntry.AlertLogID = &alertLog.ID
		}
		if err := models.CreateAcknowledgmentLog(context.Background(), s.DB, ackEntry); err != nil {
			log.Printf("HandleAcknowledge: failed to record acknowledgment for ticket %d: %v", ticketID, err)
		}
	}
}

// SendSlackMessageWithClient sends a Slack alert, reusing the provided ZendeskClient
// for requester/organization lookups (which benefit from the client's built-in cache).
func (s *SlackService) SendSlackMessageWithClient(channelID, alertType, slaLabel string, ticket *zendesk.Ticket, slaInfo *SLAInfo, alertTag string, color string, zc *ZendeskClient) error {
	logging.Debug(logging.AreaSlack, "SendSlackMessage: channelID=%s alertType=%s slaLabel=%q ticketID=%d tag=%s color=%s",
		channelID, alertType, slaLabel, ticket.ID, alertTag, color)

	ticketURL := fmt.Sprintf("https://%s.zendesk.com/agent/tickets/%d", zc.Subdomain, ticket.ID)

	requesterName := "Unknown Requester"
	requester, err := zc.GetRequesterByID(ticket.RequesterID)
	if err != nil {
		log.Printf("Failed to retrieve requester name for Ticket #%d: %v", ticket.ID, err)
	} else {
		requesterName = requester.Name
	}

	organizationName := "Unknown Organization"
	if ticket.OrganizationID > 0 {
		org, err := zc.GetOrganizationByID(ticket.OrganizationID)
		if err != nil {
			log.Printf("Failed to retrieve organization name for Ticket #%d: %v", ticket.ID, err)
		} else {
			organizationName = org.Name
		}
	}

	// Determine the SLA expiration time if present
	slaExpiration := ""
	if slaInfo != nil && len(slaInfo.PolicyMetrics) > 0 {
		slaExpiration = slackDate(slaInfo.PolicyMetrics[0].BreachAt)
	}

	// Map ticket priority levels to image URLs for color representation
	var priorityColorImages = map[string]string{
		"low":    "https://singlecolorimage.com/get/3498DB/16x16", // Blue
		"normal": "https://singlecolorimage.com/get/F1C40F/16x16", // Yellow
		"high":   "https://singlecolorimage.com/get/FFA500/16x16", // Orange
		"urgent": "https://singlecolorimage.com/get/FF0000/16x16", // Red
	}

	// Map SLA alert levels to image URLs for color representation
	var slaColorImages = map[string]string{
		"#3498DB": "https://singlecolorimage.com/get/3498DB/16x16", // Blue (3 hours remaining)
		"#F1C40F": "https://singlecolorimage.com/get/F1C40F/16x16", // Yellow (2 hours remaining)
		"#FFA500": "https://singlecolorimage.com/get/FFA500/16x16", // Orange (1 hour remaining)
		"#FF8C00": "https://singlecolorimage.com/get/FF8C00/16x16", // Darker Orange (30 minutes remaining)
		"#FF0000": "https://singlecolorimage.com/get/FF0000/16x16", // Red (15 minutes remaining / breached)
	}

	// Determine the message content based on the alert type
	var alertHeader, alertDescription string
	switch alertType {
	case "new_ticket":
		alertHeader = ":admission_tickets: *New Ticket Alert*"
		alertDescription = fmt.Sprintf("*<%s|%s>* (#%d) was opened by %s from *%s*.", ticketURL, ticket.Subject, ticket.ID, requesterName, organizationName)
	case "ticket_update":
		alertHeader = ":memo: *Ticket Update Alert*"
		alertDescription = fmt.Sprintf("*<%s|%s>* (#%d) was updated by %s from *%s*.", ticketURL, ticket.Subject, ticket.ID, requesterName, organizationName)
	case "sla_deadline":
		// Generic SLA deadline - shouldn't typically be used now
		alertHeader = ":rotating_light: *SLA Breach Warning*"
		alertDescription = fmt.Sprintf("%s for SLA on *<%s|%s>* (#%d). ", slaLabel, ticketURL, ticket.Subject, ticket.ID)
	case "sla_reply":
		// Reply SLA - check if breached or warning
		if strings.Contains(slaLabel, "BREACHED") {
			alertHeader = ":rotating_light: *Reply SLA BREACHED*"
			alertDescription = fmt.Sprintf("*Reply SLA has been breached* on *<%s|%s>* (#%d). Immediate response required!", ticketURL, ticket.Subject, ticket.ID)
		} else {
			alertHeader = ":warning: *Reply SLA Warning*"
			alertDescription = fmt.Sprintf("*%s* for Reply SLA on *<%s|%s>* (#%d). ", slaLabel, ticketURL, ticket.Subject, ticket.ID)
		}
	case "sla_resolution":
		// Resolution SLA - check if breached or warning
		if strings.Contains(slaLabel, "BREACHED") {
			alertHeader = ":rotating_light: *Resolution SLA BREACHED*"
			alertDescription = fmt.Sprintf("*Resolution SLA has been breached* on *<%s|%s>* (#%d). Immediate action required!", ticketURL, ticket.Subject, ticket.ID)
		} else {
			alertHeader = ":warning: *Resolution SLA Warning*"
			alertDescription = fmt.Sprintf("*%s* for Resolution SLA on *<%s|%s>* (#%d). ", slaLabel, ticketURL, ticket.Subject, ticket.ID)
		}
	default:
		alertHeader = ":ticket: *Ticket Alert*"
		alertDescription = fmt.Sprintf("Action required for ticket: *%s*", ticket.Subject)
	}

	// Construct the message blocks using Slack Block Kit
	blocks := []slack.Block{
		slack.NewSectionBlock(slack.NewTextBlockObject("mrkdwn", fmt.Sprintf("%s\n%s", alertHeader, alertDescription), false, false), nil, nil),
	}

	// Create a context block with priority and SLA expiration details
	contextElements := []slack.MixedElement{}

	priorityImageURL := priorityColorImages[strings.ToLower(ticket.Priority)]
	slaImageURL, slaImageExists := slaColorImages[color]

	// Add priority image if available
	if priorityImageURL != "" {
		contextElements = append(contextElements, slack.NewImageBlockElement(priorityImageURL, "Priority Level"))
	}

	// Add SLA image if applicable
	isSLAAlert := alertType == "sla_deadline" || alertType == "sla_reply" || alertType == "sla_resolution"
	if isSLAAlert && slaImageExists {
		contextElements = append(contextElements, slack.NewImageBlockElement(slaImageURL, "SLA Urgency Level"))
	}

	// Add text for priority and SLA expiration
	var contextText string
	switch {
	case isSLAAlert && strings.Contains(slaLabel, "BREACHED"):
		contextText = fmt.Sprintf("*Ticket Priority:* %s | *SLA Breached at:* %s", ticket.Priority, slaExpiration)
	case isSLAAlert:
		contextText = fmt.Sprintf("*Ticket Priority:* %s | *SLA Expires at:* %s", ticket.Priority, slaExpiration)
	default:
		contextText = fmt.Sprintf("*Ticket Priority:* %s", ticket.Priority)
	}
	contextElements = append(contextElements, slack.NewTextBlockObject("mrkdwn", contextText, false, false))

	// Add the context block
	blocks = append(blocks, slack.NewContextBlock("", contextElements...))

	// Add the acknowledgment button at the end
	blocks = append(blocks, slack.NewActionBlock("", slack.NewButtonBlockElement("acknowledge", fmt.Sprintf("acknowledge_%d", ticket.ID), slack.NewTextBlockObject("plain_text", "Acknowledge", false, false)).WithStyle(slack.StylePrimary)))

	// Create and send the message using the Slack client
	logging.Debug(logging.AreaSlack, "SendSlackMessage: posting to channel=%s with %d blocks", channelID, len(blocks))
	channelID, timestamp, err := s.client.PostMessage(channelID, slack.MsgOptionBlocks(blocks...))
	if err != nil {
		logging.Debug(logging.AreaSlack, "SendSlackMessage: FAILED - Slack API error: %v", err)
		return fmt.Errorf("failed to send Slack message: %v", err)
	}

	log.Printf("Message successfully sent to channel %s at %s", channelID, timestamp)
	logging.Debug(logging.AreaSlack, "SendSlackMessage: SUCCESS - channel=%s timestamp=%s", channelID, timestamp)
	return nil
}

// PostBlockMessage posts a Block Kit message to the given channel.
func (s *SlackService) PostBlockMessage(channelID string, blocks ...slack.Block) error {
	_, _, err := s.client.PostMessage(channelID, slack.MsgOptionBlocks(blocks...))
	if err != nil {
		return fmt.Errorf("failed to post block message: %w", err)
	}
	return nil
}

func (s *SlackService) GetUserIDByEmail(email string) (string, error) {
	user, err := s.client.GetUserByEmail(email)
	if err != nil {
		return "", err
	}

	if user.ID == "" {
		return "", errors.New("no Slack user ID found for the provided email")
	}

	return user.ID, nil
}

// SlackUserInfo holds resolved Slack user details needed for acknowledge flows.
type SlackUserInfo struct {
	Email    string
	RealName string
}

// GetSlackUserInfo retrieves a Slack user's email and real name by their Slack user ID.
func (s *SlackService) GetSlackUserInfo(slackUserID string) (*SlackUserInfo, error) {
	user, err := s.client.GetUserInfo(slackUserID)
	if err != nil {
		return nil, fmt.Errorf("failed to get Slack user info for %s: %w", slackUserID, err)
	}
	email := user.Profile.Email
	if email == "" {
		return nil, fmt.Errorf("no email found for Slack user %s", slackUserID)
	}
	realName := user.RealName
	if realName == "" {
		realName = user.Name
	}
	return &SlackUserInfo{Email: email, RealName: realName}, nil
}

func broadcastStatusUpdates(sseServer *middlewares.SSEServer, service, status, errorMsg string) {
	// Create a map to hold the event data
	data := map[string]interface{}{
		"service": service,
		"status":  status,
		"error":   errorMsg,
	}

	// Create the event payload
	event := map[string]interface{}{
		"event": "connection-status",
		"data":  data,
	}

	// Marshal the event to JSON
	message, err := json.Marshal(event)
	if err != nil {
		log.Printf("Failed to marshal status update: %v", err)
		return
	}

	// Broadcast the JSON message to all connected clients
	sseServer.NotifyAll(string(message))
}

// summaryListLimit caps how many tickets each summary section lists. Slack
// allows at most 50 blocks per message and 3,000 characters per section.
const summaryListLimit = 15

func sendSlackDM(slackService *SlackService, slackUserID string, sum *DailySummary) error {
	if slackService == nil || slackService.client == nil {
		return errors.New("slack is not connected yet")
	}
	_, _, err := slackService.client.PostMessage(slackUserID, slack.MsgOptionBlocks(summaryBlocks(sum, time.Now())...),
		slack.MsgOptionText("Your daily summary", false))
	return err
}

// summaryBlocks renders a daily summary in a fixed number of blocks, however
// many tickets it covers.
func summaryBlocks(sum *DailySummary, now time.Time) []slack.Block {
	section := func(text string) slack.Block {
		return slack.NewSectionBlock(slack.NewTextBlockObject("mrkdwn", text, false, false), nil, nil)
	}
	link := func(t *zendesk.Ticket) string {
		subject := slackEscape(t.Subject)
		if len([]rune(subject)) > 80 {
			subject = string([]rune(subject)[:79]) + "…"
		}
		if sum.Subdomain == "" {
			return fmt.Sprintf("#%d %s", t.ID, subject)
		}
		return fmt.Sprintf("<https://%s.zendesk.com/agent/tickets/%d|#%d> %s", sum.Subdomain, t.ID, t.ID, subject)
	}
	list := func(title string, tickets []zendesk.Ticket, extra func(*zendesk.Ticket) string, note string) slack.Block {
		var b strings.Builder
		fmt.Fprintf(&b, "*%s (%d)*", title, len(tickets))
		for i := range tickets {
			if i == summaryListLimit {
				fmt.Fprintf(&b, "\n…and %d more", len(tickets)-summaryListLimit)
				break
			}
			b.WriteString("\n• " + link(&tickets[i]))
			if extra != nil {
				b.WriteString(" · " + extra(&tickets[i]))
			}
		}
		if note != "" {
			b.WriteString("\n_" + note + "_")
		}
		return section(b.String())
	}

	blocks := []slack.Block{
		slack.NewHeaderBlock(slack.NewTextBlockObject("plain_text", "Your daily summary", false, false)),
		slack.NewContextBlock("", slack.NewTextBlockObject("mrkdwn",
			fmt.Sprintf("%d tickets updated since %s", len(sum.Updated), slackDate(sum.Since)), false, false)),
		slack.NewDividerBlock(),
	}

	note := ""
	if sum.AwaitingCapped {
		note = fmt.Sprintf("Checked the first %d updated tickets.", maxAwaitingChecks)
	}
	if len(sum.AwaitingReply) > 0 || note != "" {
		blocks = append(blocks, list("Waiting on your reply", sum.AwaitingReply, nil, note))
	} else {
		blocks = append(blocks, section("*Waiting on your reply*\nNothing: the customer doesn't have the last word on any of your updated tickets."))
	}

	if len(sum.WithActiveSLA) > 0 {
		blocks = append(blocks, list("Active SLAs", sum.WithActiveSLA, func(t *zendesk.Ticket) string {
			return GetSLALabel(t, sum.SLAData, now)
		}, ""))
	}

	if len(sum.CSAT) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "*Satisfaction ratings (%d)*", len(sum.CSAT))
		for i, r := range sum.CSAT {
			if i == summaryListLimit {
				fmt.Fprintf(&b, "\n…and %d more", len(sum.CSAT)-summaryListLimit)
				break
			}
			icon := ":+1:"
			if r.Score == "bad" {
				icon = ":-1:"
			}
			comment := slackEscape(r.Comment)
			if len([]rune(comment)) > 150 {
				comment = string([]rune(comment)[:149]) + "…"
			}
			if comment == "" {
				comment = "_no comment_"
			}
			fmt.Fprintf(&b, "\n%s #%d: %s", icon, r.TicketID, comment)
		}
		blocks = append(blocks, section(b.String()))
	}
	return blocks
}

// slackEscape escapes the characters Slack's mrkdwn treats as control syntax.
func slackEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
