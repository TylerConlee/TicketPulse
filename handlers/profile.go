package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"time"

	"github.com/TylerConlee/TicketPulse/models"
	"github.com/TylerConlee/TicketPulse/services"
)

var validWorkDays = map[string]bool{
	"Monday": true, "Tuesday": true, "Wednesday": true,
	"Thursday": true, "Friday": true, "Saturday": true, "Sunday": true,
}

func validateWorkDaysJSON(raw string) bool {
	var days []string
	if err := json.Unmarshal([]byte(raw), &days); err != nil {
		return false
	}
	if len(days) > 7 {
		return false
	}
	for _, d := range days {
		if !validWorkDays[d] {
			return false
		}
	}
	return true
}

// ProfileHandler handles requests related to the user's profile.
func (h *AppHandler) ProfileHandler(w http.ResponseWriter, r *http.Request, slackService *services.SlackService) {
	session, _ := store.Get(r, "session-name")
	userID, ok := session.Values["user_id"].(int)
	if !ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}

	// Retrieve the user from the database
	user, err := models.GetUserByID(h.DB, userID)
	if err != nil {
		log.Println("Error retrieving user:", err)
		http.Error(w, "Unable to retrieve user", http.StatusInternalServerError)
		return
	}

	// Handle sql.NullTime conversion to a string for display
	summaryTime := ""
	if user.SummaryTime.Valid {
		summaryTime = user.SummaryTime.Time.Format("15:04") // Adjust format as needed
	}

	// Handle updating daily summary settings
	if r.Method == "POST" && r.URL.Path == "/profile/update-summary-settings" {
		dailySummary := r.FormValue("daily_summary") == "on"
		summaryTime, err := time.Parse("15:04", r.FormValue("summary_time"))
		if err != nil {
			http.Error(w, "Invalid time format", http.StatusBadRequest)
			return
		}

		// Update user settings
		if err := user.UpdateDailySummarySettings(h.DB, dailySummary, summaryTime); err != nil {
			http.Error(w, "Unable to update settings", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/profile", http.StatusSeeOther)
		return
	}

	// Handle updating work day settings
	if r.Method == "POST" && r.URL.Path == "/profile/update-work-day-settings" {
		startTimeStr := r.FormValue("work_day_start_time")
		endTimeStr := r.FormValue("work_day_end_time")
		timezone := validTimezone(r.FormValue("timezone"))
		workDaysJSON := r.FormValue("work_days") // JSON array of day names

		startTime, err := time.Parse("15:04", startTimeStr)
		if err != nil {
			http.Error(w, "Invalid start time format", http.StatusBadRequest)
			return
		}

		endTime, err := time.Parse("15:04", endTimeStr)
		if err != nil {
			http.Error(w, "Invalid end time format", http.StatusBadRequest)
			return
		}

		if timezone == "" {
			timezone = "UTC"
		}

		if workDaysJSON == "" {
			workDaysJSON = `["Monday","Tuesday","Wednesday","Thursday","Friday"]`
		}
		if !validateWorkDaysJSON(workDaysJSON) {
			http.Error(w, "Invalid work days format", http.StatusBadRequest)
			return
		}

		if err := user.UpdateWorkDaySettings(h.DB, startTime, endTime, timezone, workDaysJSON); err != nil {
			http.Error(w, "Unable to update work day settings", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/profile", http.StatusSeeOther)
		return
	}

	// Handle updating summary filter settings
	if r.Method == "POST" && r.URL.Path == "/profile/update-summary-filters" {
		tagFilter := r.FormValue("summary_tag_filter")
		ticketFilter := r.FormValue("summary_ticket_filter")

		if tagFilter != services.TagFilterAllTags && tagFilter != services.TagFilterConfiguredTags {
			tagFilter = services.TagFilterAllTags // Default
		}

		if ticketFilter != services.TicketFilterAllTickets && ticketFilter != services.TicketFilterAssigned {
			ticketFilter = services.TicketFilterAssigned // Default
		}

		// Update filter settings
		if err := user.UpdateSummaryFilterSettings(h.DB, tagFilter, ticketFilter); err != nil {
			http.Error(w, "Unable to update filter settings", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/profile", http.StatusSeeOther)
		return
	}

	// Handle Slack User ID update
	if r.Method == "POST" && r.URL.Path == "/profile/update-profile" {
		if slackService.IsReady() {
			slackEmail := r.FormValue("slack_email")
			if slackEmail == "" {
				slackEmail = user.Email
			}

			slackUserID, err := slackService.GetUserIDByEmail(slackEmail)
			if err == nil {
				user.SlackUserID = sql.NullString{String: slackUserID, Valid: true}
				if err := models.UpdateSlackUserID(h.DB, user.Email, user.SlackUserID.String); err != nil {
					log.Printf("Error updating user Slack ID: %v", err)
					http.Error(w, "Failed to update Slack ID", http.StatusInternalServerError)
					return
				}
			} else {
				log.Printf("Error retrieving Slack ID: %v", err)
			}
		}
		http.Redirect(w, r, "/profile", http.StatusSeeOther)
		return
	}

	// Prepare common data for the template
	data, err := h.getCommonData(r, "Profile")
	if err != nil {
		http.Error(w, "Unable to retrieve common data", http.StatusInternalServerError)
		return
	}
	data["User"] = user
	data["SummaryTime"] = summaryTime
	profileTZ := h.displayLocation(&user).String()
	data["ProfileTimezone"] = profileTZ
	data["Timezones"] = timezoneOptions(profileTZ)

	// Render the template
	t := template.Must(template.ParseFiles("templates/layout.html", "templates/profile.html"))
	if err := t.ExecuteTemplate(w, "layout.html", data); err != nil {
		log.Printf("Error rendering template: %v", err)
		http.Error(w, "Unable to render template", http.StatusInternalServerError)
		return
	}
}

// OnDemandSummaryHandler handles the on-demand summary generation.
func (h *AppHandler) OnDemandSummaryHandler(w http.ResponseWriter, r *http.Request, slackService *services.SlackService) {
	session, _ := store.Get(r, "session-name")
	userID, ok := session.Values["user_id"].(int)
	if !ok {
		http.Error(w, "User ID is missing", http.StatusBadRequest)
		return
	}

	userEmail, ok := session.Values["user_email"].(string)
	if !ok || userEmail == "" {
		http.Error(w, "User email is missing", http.StatusBadRequest)
		return
	}
	log.Println("Generating on-demand summary for user:", userEmail)

	// Get user settings
	user, err := models.GetUserByID(h.DB, userID)
	if err != nil {
		log.Printf("Error retrieving user: %v", err)
		http.Error(w, "Unable to retrieve user", http.StatusInternalServerError)
		return
	}

	// Defaults when work-day settings are not configured.
	opts := services.SummaryOptions{
		UserEmail:        userEmail,
		WorkDayStart:     time.Date(2000, 1, 1, 9, 0, 0, 0, time.UTC),
		WorkDayEnd:       time.Date(2000, 1, 1, 17, 0, 0, 0, time.UTC),
		Timezone:         "UTC",
		WorkDays:         user.WorkDays,
		TagFilterMode:    user.SummaryTagFilter,
		TicketFilterMode: user.SummaryTicketFilter,
	}
	if user.WorkDayStartTime.Valid {
		opts.WorkDayStart = user.WorkDayStartTime.Time
	}
	if user.WorkDayEndTime.Valid {
		opts.WorkDayEnd = user.WorkDayEndTime.Time
	}
	if user.Timezone.Valid && user.Timezone.String != "" {
		opts.Timezone = user.Timezone.String
	}
	if opts.TagFilterMode == "" {
		opts.TagFilterMode = services.TagFilterAllTags
	}
	if opts.TicketFilterMode == "" {
		opts.TicketFilterMode = services.TicketFilterAssigned
	}
	if opts.TagFilterMode == services.TagFilterConfiguredTags {
		if tagAlerts, err := models.GetTagAlertsByUser(h.DB, userID); err == nil {
			seen := make(map[string]bool)
			for i := range tagAlerts {
				if tag := tagAlerts[i].Tag; !seen[tag] {
					seen[tag] = true
					opts.UserTags = append(opts.UserTags, tag)
				}
			}
		}
	}

	zendeskClient, err := services.NewZendeskClient(h.DB)
	if err != nil {
		log.Printf("Error creating Zendesk client: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Zendesk is not configured."})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	summary, err := zendeskClient.GenerateDailySummary(ctx, slackService, opts)
	if err != nil {
		log.Printf("Error generating summary: %v", err)
		if summary == "" {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to generate summary."})
			return
		}
	}

	// Return the summary as JSON
	_ = json.NewEncoder(w).Encode(map[string]string{"message": summary})
}
