package middlewares

import (
	"context"
	"net/http"
	"sync"
)

type contextKey string

const notificationKey contextKey = "notifications"

// maxNotifications caps the in-memory notification history. Polling adds a few
// entries every cycle, so an uncapped list grows for the life of the process.
const maxNotifications = 50

// Notification struct to hold categorized messages with severity
type Notification struct {
	Category string
	Message  string
	Severity string
}

var (
	globalNotifications []Notification
	notificationsMutex  sync.Mutex
)

// AddGlobalNotification records a notification (keeping only the most recent
// maxNotifications) and broadcasts it over SSE.
func AddGlobalNotification(sseServer *SSEServer, category, message, severity string) {
	notification := Notification{
		Category: category,
		Message:  message,
		Severity: severity,
	}

	notificationsMutex.Lock()
	globalNotifications = append(globalNotifications, notification)
	if over := len(globalNotifications) - maxNotifications; over > 0 {
		trimmed := make([]Notification, maxNotifications)
		copy(trimmed, globalNotifications[over:])
		globalNotifications = trimmed
	}
	notificationsMutex.Unlock()

	// Broadcast outside the lock so a slow SSE client can never stall page loads.
	if sseServer != nil {
		sseServer.NotifyAll(formatNotificationMessage(notification))
	}
}

// Formats the notification message for SSE
func formatNotificationMessage(notification Notification) string {
	return notification.Category + ": " + notification.Message + " (" + notification.Severity + ")"
}

// NotificationMiddleware to attach notifications to the request context
func NotificationMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		notificationsMutex.Lock()
		notifications := append([]Notification(nil), globalNotifications...)
		notificationsMutex.Unlock()

		ctx := context.WithValue(r.Context(), notificationKey, notifications)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// GetNotificationsFromContext retrieves the notifications from the request context
func GetNotificationsFromContext(r *http.Request) []Notification {
	notifications, ok := r.Context().Value(notificationKey).([]Notification)
	if !ok {
		return nil
	}
	return notifications
}
