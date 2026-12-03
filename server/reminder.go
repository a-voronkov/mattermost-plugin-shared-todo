package main

import (
	"fmt"
	"strings"
	"time"
)

// Reminder sends the once-a-day summary of a user's open assigned todos. As in the upstream
// plugin it is triggered by the webapp when it loads, not by a server-side schedule.
type Reminder struct {
	api      MattermostAPI
	store    *Store
	notifier *Notifier
	service  *Service
}

// NewReminder creates a Reminder.
func NewReminder(api MattermostAPI, store *Store, notifier *Notifier, service *Service) *Reminder {
	return &Reminder{api: api, store: store, notifier: notifier, service: service}
}

// MaybeSend sends the summary if the user wants it, has open assigned todos, and has not had
// one today (in the client's time zone, given as minutes behind UTC like JS getTimezoneOffset)
// nor within the last hour.
func (r *Reminder) MaybeSend(userID string, todos []*AssignedTodo, tzOffsetMinutes int) {
	if len(todos) == 0 {
		return
	}
	enabled, err := r.store.GetReminderEnabled(userID)
	if err != nil {
		r.api.LogWarn("Failed to read the reminder preference", "user_id", userID, "err", err.Error())
	}
	if !enabled {
		return
	}
	last, err := r.store.GetLastReminder(userID)
	if err != nil {
		r.api.LogWarn("Failed to read the last reminder time", "user_id", userID, "err", err.Error())
		return
	}

	now := r.service.now()
	if !reminderDue(last, now, tzOffsetMinutes) {
		return
	}
	// Record first: a duplicate summary is worse than a missed one.
	if err := r.store.SetLastReminder(userID, now); err != nil {
		r.api.LogError("Failed to save the last reminder time", "user_id", userID, "err", err.Error())
		return
	}
	r.notifier.DM(userID, r.summary(r.notifier.locale(userID), todos))
}

func reminderDue(lastMillis, nowMillis int64, tzOffsetMinutes int) bool {
	zone := time.FixedZone("client", -60*tzOffsetMinutes)
	now := time.UnixMilli(nowMillis).In(zone)
	last := time.UnixMilli(lastMillis).In(zone)
	if now.Sub(last) < time.Hour {
		return false
	}
	ny, nm, nd := now.Date()
	ly, lm, ld := last.Date()
	return ny != ly || nm != lm || nd != ld
}

func (r *Reminder) summary(locale string, todos []*AssignedTodo) string {
	var b strings.Builder
	b.WriteString(tr(locale, "summary.header"))
	b.WriteString("\n\n")
	for _, t := range todos {
		fmt.Fprintf(&b, "* %s (%s)\n", firstLine(t.Message), t.ChannelDisplayName)
	}
	return b.String()
}

// firstLine returns the first line of a possibly multi-line markdown message.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}
