package main

import (
	"fmt"
	"strconv"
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
	now := r.service.now()
	// Claim the day atomically before sending: two tabs loading at once must not both send,
	// and a duplicate summary is worse than a missed one.
	claimed, err := r.store.ClaimReminder(userID, now, func(last int64) bool {
		return reminderDue(last, now, tzOffsetMinutes)
	})
	if err != nil {
		r.api.LogWarn("Failed to claim the daily summary", "user_id", userID, "err", err.Error())
		return
	}
	if claimed {
		r.notifier.DM(userID, r.summary(r.notifier.locale(userID), todos))
	}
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
	lines := make([]string, 0, len(todos))
	for _, t := range todos {
		lines = append(lines, fmt.Sprintf("%s (%s)", shortLine(t.Message), t.ChannelDisplayName))
	}
	return tr(locale, "summary.header") + "\n\n" + bulletList(locale, lines)
}

const (
	// maxListLines and maxLineRunes keep a list posted by the bot well under Mattermost's
	// post size limit (16383 characters), however many and however long the todos are.
	maxListLines = 50
	maxLineRunes = 200
)

// firstLine returns the first line of a possibly multi-line markdown message.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

// shortLine is the first line of a message, cut to maxLineRunes, for one-line listings.
func shortLine(s string) string {
	line := []rune(firstLine(s))
	if len(line) > maxLineRunes {
		return string(line[:maxLineRunes]) + "…"
	}
	return string(line)
}

// bulletList renders lines as a markdown list of at most maxListLines items, saying how many
// more there are.
func bulletList(locale string, lines []string) string {
	shown := lines
	if len(shown) > maxListLines {
		shown = shown[:maxListLines]
	}
	text := "* " + strings.Join(shown, "\n* ")
	if more := len(lines) - len(shown); more > 0 {
		text += "\n\n" + tr(locale, "list.more", "count", strconv.Itoa(more))
	}
	return text
}
