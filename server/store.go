package main

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/pkg/errors"
)

const (
	// storeRetries is how many times a compare-and-set update is retried when another
	// writer changed the value between our read and write.
	storeRetries = 8

	channelKeyPrefix         = "ch_"
	assignedKeyPrefix        = "asg_"
	reminderKeyPrefix        = "reminder_"
	reminderEnabledKeyPrefix = "reminder_enabled_"
)

// errStoreContention is returned when an update kept losing the compare-and-set race.
var errStoreContention = errors.New("the todo list is being changed by someone else, try again")

// AssignmentRef points at an open todo assigned to a user.
type AssignmentRef struct {
	ChannelID string `json:"channel_id"`
	TodoID    string `json:"todo_id"`
}

// Store persists todos in the plugin KV store.
type Store struct {
	api MattermostAPI
}

// NewStore creates a Store.
func NewStore(api MattermostAPI) *Store {
	return &Store{api: api}
}

func channelKey(channelID string) string { return channelKeyPrefix + channelID }

func assignedKey(userID string) string { return assignedKeyPrefix + userID }

// GetChannelTodos loads a channel's list; a channel without todos yields an empty list.
func (s *Store) GetChannelTodos(channelID string) (*ChannelTodos, error) {
	list, _, err := s.getChannelTodos(channelID)
	return list, err
}

func (s *Store) getChannelTodos(channelID string) (*ChannelTodos, []byte, error) {
	raw, appErr := s.api.KVGet(channelKey(channelID))
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load channel todos")
	}
	list := &ChannelTodos{Todos: []*Todo{}}
	if raw == nil {
		return list, nil, nil
	}
	if err := json.Unmarshal(raw, list); err != nil {
		return nil, nil, errors.Wrapf(err, "failed to decode todos of channel %s", channelID)
	}
	if list.Todos == nil {
		list.Todos = []*Todo{}
	}
	return list, raw, nil
}

// UpdateChannelTodos applies fn to the channel's list and stores the result atomically,
// retrying on concurrent modification. fn may be called more than once and must not have
// side effects outside the list. If fn returns an error nothing is stored.
func (s *Store) UpdateChannelTodos(channelID string, fn func(*ChannelTodos) error) (*ChannelTodos, error) {
	for i := 0; i < storeRetries; i++ {
		list, raw, err := s.getChannelTodos(channelID)
		if err != nil {
			return nil, err
		}
		if err = fn(list); err != nil {
			return nil, err
		}
		updated, err := json.Marshal(list)
		if err != nil {
			return nil, errors.Wrap(err, "failed to encode channel todos")
		}
		ok, appErr := s.api.KVCompareAndSet(channelKey(channelID), raw, updated)
		if appErr != nil {
			return nil, errors.Wrap(appErr, "failed to save channel todos")
		}
		if ok {
			return list, nil
		}
	}
	return nil, errStoreContention
}

// GetAssignments returns the user's index of assigned open todos.
func (s *Store) GetAssignments(userID string) ([]AssignmentRef, error) {
	refs, _, err := s.getAssignments(userID)
	return refs, err
}

func (s *Store) getAssignments(userID string) ([]AssignmentRef, []byte, error) {
	raw, appErr := s.api.KVGet(assignedKey(userID))
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load assignments")
	}
	refs := []AssignmentRef{}
	if raw == nil {
		return refs, nil, nil
	}
	if err := json.Unmarshal(raw, &refs); err != nil {
		return nil, nil, errors.Wrapf(err, "failed to decode assignments of user %s", userID)
	}
	return refs, raw, nil
}

// UpdateAssignments applies fn to the user's assignment index and stores it atomically.
func (s *Store) UpdateAssignments(userID string, fn func([]AssignmentRef) []AssignmentRef) error {
	for i := 0; i < storeRetries; i++ {
		refs, raw, err := s.getAssignments(userID)
		if err != nil {
			return err
		}
		refs = fn(refs)
		updated, err := json.Marshal(refs)
		if err != nil {
			return errors.Wrap(err, "failed to encode assignments")
		}
		ok, appErr := s.api.KVCompareAndSet(assignedKey(userID), raw, updated)
		if appErr != nil {
			return errors.Wrap(appErr, "failed to save assignments")
		}
		if ok {
			return nil
		}
	}
	return errStoreContention
}

// AddAssignment adds a ref to the user's index unless it is already there.
func (s *Store) AddAssignment(userID string, ref AssignmentRef) error {
	return s.UpdateAssignments(userID, func(refs []AssignmentRef) []AssignmentRef {
		for _, r := range refs {
			if r == ref {
				return refs
			}
		}
		return append([]AssignmentRef{ref}, refs...)
	})
}

// RemoveAssignments removes the given todos of one channel from the user's index.
func (s *Store) RemoveAssignments(userID, channelID string, todoIDs ...string) error {
	drop := make(map[string]bool, len(todoIDs))
	for _, id := range todoIDs {
		drop[id] = true
	}
	return s.UpdateAssignments(userID, func(refs []AssignmentRef) []AssignmentRef {
		kept := refs[:0]
		for _, r := range refs {
			if !(r.ChannelID == channelID && drop[r.TodoID]) {
				kept = append(kept, r)
			}
		}
		return kept
	})
}

// GetLastReminder returns when the user last got the daily summary (ms), 0 if never.
func (s *Store) GetLastReminder(userID string) (int64, error) {
	raw, appErr := s.api.KVGet(reminderKeyPrefix + userID)
	if appErr != nil {
		return 0, errors.Wrap(appErr, "failed to load last reminder time")
	}
	if raw == nil {
		return 0, nil
	}
	at, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil {
		return 0, errors.Wrap(err, "failed to parse last reminder time")
	}
	return at, nil
}

// SetLastReminder records when the user got the daily summary.
func (s *Store) SetLastReminder(userID string, at int64) error {
	if appErr := s.api.KVSet(reminderKeyPrefix+userID, []byte(strconv.FormatInt(at, 10))); appErr != nil {
		return errors.Wrap(appErr, "failed to save last reminder time")
	}
	return nil
}

// GetReminderEnabled returns the user's daily summary preference, default on.
func (s *Store) GetReminderEnabled(userID string) (bool, error) {
	raw, appErr := s.api.KVGet(reminderEnabledKeyPrefix + userID)
	if appErr != nil {
		return true, errors.Wrap(appErr, "failed to load reminder preference")
	}
	if raw == nil {
		return true, nil
	}
	enabled, err := strconv.ParseBool(string(raw))
	if err != nil {
		return true, fmt.Errorf("failed to parse reminder preference %q: %w", raw, err)
	}
	return enabled, nil
}

// SetReminderEnabled stores the user's daily summary preference.
func (s *Store) SetReminderEnabled(userID string, enabled bool) error {
	if appErr := s.api.KVSet(reminderEnabledKeyPrefix+userID, []byte(strconv.FormatBool(enabled))); appErr != nil {
		return errors.Wrap(appErr, "failed to save reminder preference")
	}
	return nil
}
