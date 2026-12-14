package models

import (
	"database/sql"
	"encoding/gob"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/TylerConlee/TicketPulse/db"
)

// ErrUserNotFound is returned when a user lookup finds no matching record.
var ErrUserNotFound = errors.New("user not found")

func init() {
	// Register the Role type with gob
	gob.Register(Role(""))
}

type Role string

const (
	AdminRole Role = "admin"
	AgentRole Role = "agent"
)

type User struct {
	ID                  int
	Email               string
	Name                string
	Role                Role
	DailySummary        bool
	SelectedTags        []TagAlert     // New field for storing tag-specific alerts
	SummaryTime         sql.NullTime   // The preferred time for the daily summary
	SlackUserID         sql.NullString // The user's Slack ID for direct messages
	WorkDayStartTime    sql.NullTime   // Start time of work day
	WorkDayEndTime      sql.NullTime   // End time of work day
	Timezone            sql.NullString // User's timezone (e.g., "America/New_York")
	WorkDays            string         // JSON array of work days (e.g., ["Monday", "Tuesday", ...])
	SummaryTagFilter    string         // "all_tags" or "configured_tags"
	SummaryTicketFilter string         // "all_tickets" or "assigned_tickets"
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type TagAlert struct {
	ID               int
	UserID           int
	Tag              string
	SlackChannelID   string
	SlackChannelName string
	AlertType        string
	Conditions       string // JSON-encoded rule conditions; "" = tag only
	User             User
}

// CreateUser adds a new user to the database
func CreateUser(db db.Database, email, name string, role Role, dailySummary bool) error {

	_, err := db.Exec(`INSERT INTO users (email, name, role, daily_summary ) VALUES (?, ?, ?, ?)`,
		email, name, role, dailySummary)
	return err
}

// UpdateUser updates a user's information in the database
func UpdateUser(db db.Database, user *User) error {

	_, err := db.Exec(
		`UPDATE users SET name = ?, role = ?, daily_summary = ? WHERE id = ?`,
		user.Name, user.Role, user.DailySummary, user.ID,
	)
	return err
}

func UpdateSlackUserID(db db.Database, email string, slackUserID string) error {
	query := `UPDATE users SET slack_user_id = ? WHERE email = ?`
	_, err := db.Exec(query, slackUserID, email)
	if err != nil {
		log.Printf("Error updating Slack User ID for email %s: %v", email, err)
		return err
	}
	return nil
}

// GetUserByEmail retrieves a user by their email.
// Returns ErrUserNotFound if no user exists with the given email.
func GetUserByEmail(db db.Database, email string) (User, error) {
	var user User
	row := db.QueryRow("SELECT id, email, name, role, daily_summary, slack_user_id FROM users WHERE LOWER(email) = LOWER(?)", email)
	err := row.Scan(&user.ID, &user.Email, &user.Name, &user.Role, &user.DailySummary, &user.SlackUserID)
	if err != nil {
		if err == sql.ErrNoRows {
			return user, ErrUserNotFound
		}
		return user, err
	}
	return user, nil
}

// GetUserByID retrieves a user by their ID
func GetUserByID(db db.Database, id int) (User, error) {
	row := db.QueryRow(`SELECT id, email, name, role, daily_summary, summary_time, slack_user_id, work_day_start_time, work_day_end_time, timezone, work_days, summary_tag_filter, summary_ticket_filter FROM users WHERE id = ?`, id)
	var user User
	var workDayStartTimeStr, workDayEndTimeStr sql.NullString
	var timezone sql.NullString
	var workDays, summaryTagFilter, summaryTicketFilter sql.NullString

	err := row.Scan(&user.ID, &user.Email, &user.Name, &user.Role, &user.DailySummary, &user.SummaryTime, &user.SlackUserID, &workDayStartTimeStr, &workDayEndTimeStr, &timezone, &workDays, &summaryTagFilter, &summaryTicketFilter)
	if err != nil {
		return user, err
	}

	// Convert sql.NullString to regular string or handle NULL case
	slackUserID := ""
	if user.SlackUserID.Valid {
		slackUserID = user.SlackUserID.String
	}
	user.SlackUserID = sql.NullString{String: slackUserID, Valid: user.SlackUserID.Valid}

	summaryTime := time.Time{}
	if user.SummaryTime.Valid {
		summaryTime = user.SummaryTime.Time
	}
	user.SummaryTime = sql.NullTime{Time: summaryTime, Valid: user.SummaryTime.Valid}

	// Handle work day fields - parse time strings
	if workDayStartTimeStr.Valid && workDayStartTimeStr.String != "" {
		if t, err := time.Parse("15:04:05", workDayStartTimeStr.String); err == nil {
			user.WorkDayStartTime = sql.NullTime{Time: t, Valid: true}
		} else if t, err := time.Parse("15:04", workDayStartTimeStr.String); err == nil {
			user.WorkDayStartTime = sql.NullTime{Time: t, Valid: true}
		}
	}
	if workDayEndTimeStr.Valid && workDayEndTimeStr.String != "" {
		if t, err := time.Parse("15:04:05", workDayEndTimeStr.String); err == nil {
			user.WorkDayEndTime = sql.NullTime{Time: t, Valid: true}
		} else if t, err := time.Parse("15:04", workDayEndTimeStr.String); err == nil {
			user.WorkDayEndTime = sql.NullTime{Time: t, Valid: true}
		}
	}
	user.Timezone = timezone
	if workDays.Valid {
		user.WorkDays = workDays.String
	}
	if summaryTagFilter.Valid {
		user.SummaryTagFilter = summaryTagFilter.String
	}
	if summaryTicketFilter.Valid {
		user.SummaryTicketFilter = summaryTicketFilter.String
	}

	return user, err
}

// GetAllUsers retrieves all users from the database.
func GetAllUsers(db db.Database) ([]User, error) {
	rows, err := db.Query("SELECT id, email, name, role, daily_summary FROM users")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var users []User
	for rows.Next() {
		var user User
		err = rows.Scan(&user.ID, &user.Email, &user.Name, &user.Role, &user.DailySummary)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

// GetAllUsersPaginated retrieves users with LIMIT and OFFSET for pagination.
func GetAllUsersPaginated(db db.Database, limit, offset int) ([]User, error) {
	rows, err := db.Query("SELECT id, email, name, role, daily_summary FROM users ORDER BY id LIMIT ? OFFSET ?", limit, offset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var users []User
	for rows.Next() {
		var user User
		err = rows.Scan(&user.ID, &user.Email, &user.Name, &user.Role, &user.DailySummary)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func IsFirstUser(db db.Database) bool {
	row := db.QueryRow("SELECT COUNT(*) FROM users")
	var count int
	err := row.Scan(&count)
	if err != nil {
		log.Fatal(err)
	}
	return count == 0
}

func GetFirstUserID(db db.Database) (int, error) {
	var id int
	err := db.QueryRow("SELECT id FROM users ORDER BY id ASC LIMIT 1").Scan(&id)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, nil // No users in the database
		}
		return 0, err
	}
	return id, nil
}

func DeleteUserByID(db db.Database, userID int) error {
	_, err := db.Exec("DELETE FROM users WHERE id = ?", userID)
	return err
}

func GetUserCount(db db.Database) (int, error) {
	var count int
	err := db.QueryRow("SELECT COUNT(*) FROM users").Scan(&count)
	if err != nil {
		return 0, err
	}
	return count, nil
}

// CreateTagAlert adds a new tag alert configuration for a user
func CreateTagAlert(db db.Database, userID int, tag, slackChannelID, slackChannelName, alertType string) error {
	return CreateTagAlertWithConditions(db, userID, tag, slackChannelID, slackChannelName, alertType, "")
}

// CreateTagAlertWithConditions adds an alert rule with optional JSON conditions.
func CreateTagAlertWithConditions(db db.Database, userID int, tag, slackChannelID, slackChannelName, alertType, conditions string) error {
	_, err := db.Exec(`INSERT INTO user_tag_alerts (user_id, tag, slack_channel_id, slack_channel_name, alert_type, conditions) VALUES (?, ?, ?, ?, ?, ?)`,
		userID, tag, slackChannelID, slackChannelName, alertType, conditions)
	return err
}

// UpdateTagAlertConditions replaces a rule's conditions.
func UpdateTagAlertConditions(db db.Database, alertID int, conditions string) error {
	_, err := db.Exec(`UPDATE user_tag_alerts SET conditions = ? WHERE id = ?`, conditions, alertID)
	return err
}

// GetTagAlertsByUser retrieves all tag alerts for a specific user
func GetTagAlertsByUser(db db.Database, userID int) ([]TagAlert, error) {
	rows, err := db.Query(`SELECT id, user_id, tag, slack_channel_id, slack_channel_name, alert_type, conditions FROM user_tag_alerts WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var alerts []TagAlert
	for rows.Next() {
		var alert TagAlert
		err = rows.Scan(&alert.ID, &alert.UserID, &alert.Tag, &alert.SlackChannelID, &alert.SlackChannelName, &alert.AlertType, &alert.Conditions)
		if err != nil {
			return nil, err
		}
		alerts = append(alerts, alert)
	}
	return alerts, rows.Err()
}

// GetTagAlertByID retrieves a single tag alert by its ID.
func GetTagAlertByID(db db.Database, alertID int) (TagAlert, error) {
	var alert TagAlert
	err := db.QueryRow(`SELECT id, user_id, tag, slack_channel_id, slack_channel_name, alert_type, conditions FROM user_tag_alerts WHERE id = ?`, alertID).
		Scan(&alert.ID, &alert.UserID, &alert.Tag, &alert.SlackChannelID, &alert.SlackChannelName, &alert.AlertType, &alert.Conditions)
	return alert, err
}

// DeleteTagAlert removes a specific tag alert configuration
func DeleteTagAlert(db db.Database, alertID int) error {
	_, err := db.Exec(`DELETE FROM user_tag_alerts WHERE id = ?`, alertID)
	return err
}

// ValidRole checks if a role string is one of the allowed values.
func ValidRole(r Role) bool {
	return r == AdminRole || r == AgentRole
}
func GetAllTagAlerts(db db.Database) ([]TagAlert, error) {
	rows, err := db.Query(`
		SELECT 
			uta.id, uta.tag, uta.slack_channel_id, uta.slack_channel_name, uta.alert_type, uta.conditions,
			u.id, u.name, u.email 
		FROM 
			user_tag_alerts uta 
		INNER JOIN 
			users u ON uta.user_id = u.id
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var alerts []TagAlert
	for rows.Next() {
		var alert TagAlert
		var user User
		err = rows.Scan(&alert.ID, &alert.Tag, &alert.SlackChannelID, &alert.SlackChannelName, &alert.AlertType, &alert.Conditions, &user.ID, &user.Name, &user.Email)
		if err != nil {
			return nil, err
		}
		alert.User = user
		alerts = append(alerts, alert)
	}
	return alerts, rows.Err()
}

// GetAllTagAlertsPaginated retrieves tag alerts with LIMIT and OFFSET for pagination.
func GetAllTagAlertsPaginated(db db.Database, limit, offset int) ([]TagAlert, error) {
	rows, err := db.Query(`
		SELECT 
			uta.id, uta.tag, uta.slack_channel_id, uta.slack_channel_name, uta.alert_type, uta.conditions,
			u.id, u.name, u.email 
		FROM 
			user_tag_alerts uta 
		INNER JOIN 
			users u ON uta.user_id = u.id
		ORDER BY uta.id
		LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var alerts []TagAlert
	for rows.Next() {
		var alert TagAlert
		var user User
		err = rows.Scan(&alert.ID, &alert.Tag, &alert.SlackChannelID, &alert.SlackChannelName, &alert.AlertType, &alert.Conditions, &user.ID, &user.Name, &user.Email)
		if err != nil {
			return nil, err
		}
		alert.User = user
		alerts = append(alerts, alert)
	}
	return alerts, rows.Err()
}

// UpdateDailySummarySettings updates the user's daily summary settings.
func (u *User) UpdateDailySummarySettings(db db.Database, dailySummary bool, summaryTime time.Time) error {
	_, err := db.Exec(`UPDATE users SET daily_summary = ?, summary_time = ? WHERE id = ?`, dailySummary, summaryTime, u.ID)
	return err
}

// GetUsersWithDailySummaryEnabled returns a list of users who have enabled the daily summary.
func GetUsersWithDailySummaryEnabled(db db.Database) ([]User, error) {
	rows, err := db.Query(`SELECT id, name, email, role, daily_summary, summary_time, slack_user_id, work_day_start_time, work_day_end_time, timezone, work_days, summary_tag_filter, summary_ticket_filter FROM users WHERE daily_summary = 1`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var users []User
	for rows.Next() {
		var user User
		var workDayStartTimeStr, workDayEndTimeStr sql.NullString
		var timezone sql.NullString
		var workDays, summaryTagFilter, summaryTicketFilter sql.NullString

		err := rows.Scan(&user.ID, &user.Name, &user.Email, &user.Role, &user.DailySummary, &user.SummaryTime, &user.SlackUserID, &workDayStartTimeStr, &workDayEndTimeStr, &timezone, &workDays, &summaryTagFilter, &summaryTicketFilter)
		if err != nil {
			return nil, err
		}

		// Parse work day time strings
		if workDayStartTimeStr.Valid && workDayStartTimeStr.String != "" {
			if t, err := time.Parse("15:04:05", workDayStartTimeStr.String); err == nil {
				user.WorkDayStartTime = sql.NullTime{Time: t, Valid: true}
			} else if t, err := time.Parse("15:04", workDayStartTimeStr.String); err == nil {
				user.WorkDayStartTime = sql.NullTime{Time: t, Valid: true}
			}
		}
		if workDayEndTimeStr.Valid && workDayEndTimeStr.String != "" {
			if t, err := time.Parse("15:04:05", workDayEndTimeStr.String); err == nil {
				user.WorkDayEndTime = sql.NullTime{Time: t, Valid: true}
			} else if t, err := time.Parse("15:04", workDayEndTimeStr.String); err == nil {
				user.WorkDayEndTime = sql.NullTime{Time: t, Valid: true}
			}
		}
		user.Timezone = timezone
		if workDays.Valid {
			user.WorkDays = workDays.String
		}
		if summaryTagFilter.Valid {
			user.SummaryTagFilter = summaryTagFilter.String
		}
		if summaryTicketFilter.Valid {
			user.SummaryTicketFilter = summaryTicketFilter.String
		}

		users = append(users, user)
	}
	return users, rows.Err()
}

// UpdateWorkDaySettings updates the user's work day settings.
func (u *User) UpdateWorkDaySettings(db db.Database, startTime, endTime time.Time, timezone string, workDays string) error {
	_, err := db.Exec(`UPDATE users SET work_day_start_time = ?, work_day_end_time = ?, timezone = ?, work_days = ? WHERE id = ?`,
		startTime.Format("15:04:05"), endTime.Format("15:04:05"), timezone, workDays, u.ID)
	if err != nil {
		return fmt.Errorf("failed to update work day settings: %w", err)
	}
	u.WorkDayStartTime = sql.NullTime{Time: startTime, Valid: true}
	u.WorkDayEndTime = sql.NullTime{Time: endTime, Valid: true}
	u.Timezone = sql.NullString{String: timezone, Valid: true}
	u.WorkDays = workDays
	return nil
}

// UpdateSummaryFilterSettings updates the user's summary filter settings.
func (u *User) UpdateSummaryFilterSettings(db db.Database, tagFilter, ticketFilter string) error {
	_, err := db.Exec(`UPDATE users SET summary_tag_filter = ?, summary_ticket_filter = ? WHERE id = ?`,
		tagFilter, ticketFilter, u.ID)
	if err != nil {
		return fmt.Errorf("failed to update summary filter settings: %w", err)
	}
	u.SummaryTagFilter = tagFilter
	u.SummaryTicketFilter = ticketFilter
	return nil
}
