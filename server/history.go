package main

import (
	"encoding/json"
	"sort"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	historyKeyPrefix = "hist_"

	// maxHistoryEntries bounds the history kept per todo; the oldest entries are dropped.
	maxHistoryEntries = 200
	// historyRetentionSeconds is how long the history of a deleted todo stays readable.
	historyRetentionSeconds = 30 * 24 * 60 * 60

	historyCreated = "created"
	historyUpdated = "updated"
	historyDeleted = "deleted"
)

// FieldChange is the old and new value of one field in a history entry.
type FieldChange struct {
	From any `json:"from"`
	To   any `json:"to"`
}

// HistoryEntry records one change of a todo.
type HistoryEntry struct {
	At      int64  `json:"at"`
	ActorID string `json:"actor_id"`
	Action  string `json:"action"`
	// Auto marks a change the actor did not ask for: a parent completed or reopened by
	// AutoComplete, subtasks moved up when their parent was deleted.
	Auto    bool                   `json:"auto,omitempty"`
	Changes map[string]FieldChange `json:"changes,omitempty"`
}

// historyRecord is the stored history of one todo, oldest entry first.
type historyRecord struct {
	ChannelID string         `json:"channel_id"`
	Entries   []HistoryEntry `json:"entries"`
	// Expiring: the todo was deleted, so the history expires historyRetentionSeconds after
	// its last entry.
	Expiring bool `json:"expiring,omitempty"`
}

// trackedFields are the fields a history entry reports, with how to read them.
var trackedFields = []struct {
	name string
	get  func(*Todo) any
}{
	{"message", func(t *Todo) any { return t.Message }},
	{"description", func(t *Todo) any { return t.Description }},
	{"status", func(t *Todo) any { return t.Status }},
	{"blocked_reason", func(t *Todo) any { return t.BlockedReason }},
	{"assignee_id", func(t *Todo) any { return t.AssigneeID }},
	{"parent_id", func(t *Todo) any { return t.ParentID }},
	{"auto_complete", func(t *Todo) any { return t.AutoComplete }},
	{"result", func(t *Todo) any { return t.Result }},
	{"external_ref", func(t *Todo) any { return t.ExternalRef }},
	// Set once, on creation; recorded so that a todo a bot created for someone says so.
	{"creator_id", func(t *Todo) any { return t.CreatorID }},
	{"created_via", func(t *Todo) any { return t.CreatedVia }},
	// Set once, on creation by a recurring series.
	{"series_id", func(t *Todo) any { return t.SeriesID }},
	{"occurrence_at", func(t *Todo) any { return t.OccurrenceAt }},
}

// historyChanges returns the tracked fields that differ between before and after. A nil
// before (a created todo) reports the fields that are set; a nil after reports nothing.
func historyChanges(before, after *Todo) map[string]FieldChange {
	if after == nil {
		return nil
	}
	changes := map[string]FieldChange{}
	for _, f := range trackedFields {
		to := f.get(after)
		if before == nil {
			if to != "" && to != false && to != int64(0) {
				changes[f.name] = FieldChange{From: nil, To: to}
			}
			continue
		}
		if from := f.get(before); from != to {
			changes[f.name] = FieldChange{From: from, To: to}
		}
	}
	return changes
}

func historyKey(todoID string) string { return historyKeyPrefix + todoID }

// AppendHistory adds entry to the todo's history. With expire, the history is kept for
// historyRetentionSeconds more and then disappears (the todo is gone). That is remembered: an
// entry appended later (the side effects of requests run concurrently, so an update may be
// recorded after the deletion) keeps the expiry instead of making the history permanent.
func (s *Store) AppendHistory(todoID, channelID string, entry HistoryEntry, expire bool) error {
	key := historyKey(todoID)
	for i := 0; i < storeRetries; i++ {
		contentionPause(i)
		raw, appErr := s.api.KVGet(key)
		if appErr != nil {
			return errors.Wrap(appErr, "failed to load todo history")
		}
		record := &historyRecord{ChannelID: channelID}
		if raw != nil {
			if err := json.Unmarshal(raw, record); err != nil {
				return errors.Wrapf(err, "failed to decode the history of todo %s", todoID)
			}
		}
		record.Entries = append(record.Entries, entry)
		if extra := len(record.Entries) - maxHistoryEntries; extra > 0 {
			record.Entries = record.Entries[extra:]
		}
		record.Expiring = record.Expiring || expire
		var expireIn int64
		if record.Expiring {
			expireIn = historyRetentionSeconds
		}
		updated, err := json.Marshal(record)
		if err != nil {
			return errors.Wrap(err, "failed to encode todo history")
		}
		ok, appErr := s.api.KVSetWithOptions(key, updated, model.PluginKVSetOptions{
			Atomic:          true,
			OldValue:        raw,
			ExpireInSeconds: expireIn,
		})
		if appErr != nil {
			return errors.Wrap(appErr, "failed to save todo history")
		}
		if ok {
			return nil
		}
	}
	return errStoreContention
}

// GetHistory returns the todo's history, newest entry first, and the channel it belongs to.
// A todo without history yields no entries and channelID "".
func (s *Store) GetHistory(todoID string) (channelID string, entries []HistoryEntry, err error) {
	raw, appErr := s.api.KVGet(historyKey(todoID))
	if appErr != nil {
		return "", nil, errors.Wrap(appErr, "failed to load todo history")
	}
	if raw == nil {
		return "", []HistoryEntry{}, nil
	}
	record := &historyRecord{}
	if err := json.Unmarshal(raw, record); err != nil {
		return "", nil, errors.Wrapf(err, "failed to decode the history of todo %s", todoID)
	}
	// Stored oldest first; appends of concurrent requests can land out of order, so sort by
	// time, keeping later appends first among entries of the same time.
	entries = make([]HistoryEntry, 0, len(record.Entries))
	for i := len(record.Entries) - 1; i >= 0; i-- {
		entries = append(entries, record.Entries[i])
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].At > entries[j].At })
	return record.ChannelID, entries, nil
}
