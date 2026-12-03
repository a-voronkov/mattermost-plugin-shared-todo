package main

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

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

	// maxChannelListBytes bounds the stored list of one channel. Every request reads and writes
	// the whole value, and the database column has a size limit, so a list may not grow past
	// this; updates that shrink it are always allowed.
	maxChannelListBytes = 4 << 20
)

// errStoreContention is returned when an update kept losing the compare-and-set race.
var errStoreContention = errors.New("the todo list is being changed by someone else, try again")

// contentionPause is called before each attempt of a compare-and-set loop. From the second
// attempt on it waits a little, longer each time and randomized, so that writers that just
// collided do not collide again in lockstep (agents often change one list at once).
func contentionPause(attempt int) {
	if attempt > 0 {
		time.Sleep(time.Duration(rand.Int64N(int64(attempt) * int64(5*time.Millisecond)))) //nolint:gosec // jitter
	}
}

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

// UpdateChannelTodos applies fn to the channel's list and stores the result atomically as the
// list's next revision, retrying on concurrent modification. fn may be called more than once
// and must not have side effects outside the list. If fn returns an error nothing is stored,
// and the list fn last worked on is returned with it.
func (s *Store) UpdateChannelTodos(channelID string, fn func(*ChannelTodos) error) (*ChannelTodos, error) {
	return s.updateChannelTodos(channelID, func(list *ChannelTodos) (bool, error) { return true, fn(list) })
}

// updateChannelBookkeeping is UpdateChannelTodos for an update that only changes counters (a
// todo's comment_count): it may grow a list past maxChannelListBytes by those few bytes. The
// limit keeps todos from being added; refusing a count would leave it wrong for good, since
// every retry would be refused the same way.
func (s *Store) updateChannelBookkeeping(channelID string, fn func(*ChannelTodos) error) (*ChannelTodos, error) {
	return s.updateChannelTodos(channelID, func(list *ChannelTodos) (bool, error) { return false, fn(list) })
}

// updateChannelTodos is UpdateChannelTodos where fn also tells, for the update it made, whether
// it must keep the list within maxChannelListBytes (see updateChannelBookkeeping).
func (s *Store) updateChannelTodos(channelID string, fn func(*ChannelTodos) (limitGrowth bool, err error)) (*ChannelTodos, error) {
	for i := 0; i < storeRetries; i++ {
		contentionPause(i)
		list, raw, err := s.getChannelTodos(channelID)
		if err != nil {
			return nil, err
		}
		limitGrowth, err := fn(list)
		if err != nil {
			return list, err
		}
		list.Rev++
		updated, err := json.Marshal(list)
		if err != nil {
			return nil, errors.Wrap(err, "failed to encode channel todos")
		}
		if limitGrowth && len(updated) > maxChannelListBytes && len(updated) > len(raw) {
			return nil, conflict("the todo list of this channel is too large; delete some todos first")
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
	index, _, err := s.getAssignmentIndex(userID)
	if err != nil {
		return nil, err
	}
	return index.Refs, nil
}

// assignmentIndex is the stored form of a user's index. Rev grows with every write, so a
// compare-and-set based on an older read always fails, even when the refs are the same again
// (an A-B-A of the content would otherwise let a stale writer through).
type assignmentIndex struct {
	Rev  int64           `json:"rev"`
	Refs []AssignmentRef `json:"refs"`
}

func (s *Store) getAssignmentIndex(userID string) (*assignmentIndex, []byte, error) {
	raw, appErr := s.api.KVGet(assignedKey(userID))
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load assignments")
	}
	index := &assignmentIndex{Refs: []AssignmentRef{}}
	if raw == nil {
		return index, nil, nil
	}
	if err := json.Unmarshal(raw, index); err != nil {
		return nil, nil, errors.Wrapf(err, "failed to decode assignments of user %s", userID)
	}
	if index.Refs == nil {
		index.Refs = []AssignmentRef{}
	}
	return index, raw, nil
}

// putAssignmentIndex stores refs as the next revision of the index read as raw.
func (s *Store) putAssignmentIndex(userID string, read *assignmentIndex, raw []byte, refs []AssignmentRef) (bool, error) {
	updated, err := json.Marshal(&assignmentIndex{Rev: read.Rev + 1, Refs: refs})
	if err != nil {
		return false, errors.Wrap(err, "failed to encode assignments")
	}
	ok, appErr := s.api.KVCompareAndSet(assignedKey(userID), raw, updated)
	if appErr != nil {
		return false, errors.Wrap(appErr, "failed to save assignments")
	}
	return ok, nil
}

// UpdateAssignments applies fn to the user's assignment index and stores it atomically.
func (s *Store) UpdateAssignments(userID string, fn func([]AssignmentRef) []AssignmentRef) error {
	for i := 0; i < storeRetries; i++ {
		contentionPause(i)
		index, raw, err := s.getAssignmentIndex(userID)
		if err != nil {
			return err
		}
		ok, err := s.putAssignmentIndex(userID, index, raw, fn(index.Refs))
		if err != nil {
			return err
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

// SyncAssignments makes the user's index agree with the stored channel list for the given
// todos: a todo is indexed exactly when it exists, is open and is assigned to the user.
//
// The channel list is read inside the index's compare-and-set loop, after the index, and
// every sync writes a new revision, even when the refs come out the same. So of two syncs
// that overlap, the one that read the index first fails its compare-and-set and re-reads
// both: the index always ends up reflecting a channel state at least as new as every other
// writer's, and concurrent operations on a todo cannot leave the index missing it while open.
func (s *Store) SyncAssignments(userID, channelID string, todoIDs ...string) error {
	if userID == "" || len(todoIDs) == 0 {
		return nil
	}
	for i := 0; i < storeRetries; i++ {
		contentionPause(i)
		index, raw, err := s.getAssignmentIndex(userID)
		if err != nil {
			return err
		}
		refs := index.Refs
		list, err := s.GetChannelTodos(channelID)
		if err != nil {
			return err
		}

		want := map[string]bool{}
		for _, id := range todoIDs {
			todo, _ := list.Find(id)
			want[id] = todo != nil && todo.IsOpen() && todo.AssigneeID == userID
		}
		updated := make([]AssignmentRef, 0, len(refs)+len(todoIDs))
		present := map[string]bool{}
		for _, r := range refs {
			if keep, managed := want[r.TodoID]; r.ChannelID == channelID && managed {
				if !keep || present[r.TodoID] {
					continue
				}
				present[r.TodoID] = true
			}
			updated = append(updated, r)
		}
		for _, id := range todoIDs {
			if want[id] && !present[id] {
				present[id] = true
				updated = append([]AssignmentRef{{ChannelID: channelID, TodoID: id}}, updated...)
			}
		}

		ok, err := s.putAssignmentIndex(userID, index, raw, updated)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	return errStoreContention
}

// ReconcileChannelAssignments repairs the viewer's entire index for one channel, including
// refs that a failed SyncAssignments never added. It returns the authoritative channel list
// used for the repair so List need not read it a second time. Other channels are untouched.
//
// Read the index before the channel inside every CAS attempt, as in SyncAssignments. A lost
// race must reload both, never reuse an old channel snapshot. Unlike mutation-side syncs,
// an already-correct read-side repair does not write a revision or emit any side effects.
// This is an eventual repair: another failed sync racing this read is healed on the next
// channel list load. No extra repair keys, process-local queues or background jobs are needed.
func (s *Store) ReconcileChannelAssignments(userID, channelID string) (*ChannelTodos, bool, error) {
	for i := 0; i < storeRetries; i++ {
		contentionPause(i)
		index, raw, err := s.getAssignmentIndex(userID)
		if err != nil {
			return nil, false, err
		}
		list, err := s.GetChannelTodos(channelID)
		if err != nil {
			return nil, false, err
		}

		want := map[string]bool{}
		for _, todo := range list.Todos {
			if todo.IsOpen() && todo.AssigneeID == userID {
				want[todo.ID] = true
			}
		}
		updated := make([]AssignmentRef, 0, len(index.Refs)+len(want))
		present := map[string]bool{}
		for _, ref := range index.Refs {
			if ref.ChannelID == channelID {
				if !want[ref.TodoID] || present[ref.TodoID] {
					continue
				}
				present[ref.TodoID] = true
			}
			updated = append(updated, ref)
		}
		for _, todo := range list.Todos {
			if want[todo.ID] && !present[todo.ID] {
				present[todo.ID] = true
				updated = append(updated, AssignmentRef{ChannelID: channelID, TodoID: todo.ID})
			}
		}
		if slices.Equal(index.Refs, updated) {
			return list, false, nil
		}
		ok, err := s.putAssignmentIndex(userID, index, raw, updated)
		if err != nil {
			return nil, false, err
		}
		if ok {
			return list, true, nil
		}
	}
	return nil, false, errStoreContention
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

// ClaimReminder records now as the user's last summary time if due(last) holds for the stored
// time, atomically: of concurrent callers at most one gets true.
func (s *Store) ClaimReminder(userID string, now int64, due func(last int64) bool) (bool, error) {
	key := reminderKeyPrefix + userID
	raw, appErr := s.api.KVGet(key)
	if appErr != nil {
		return false, errors.Wrap(appErr, "failed to load last reminder time")
	}
	var last int64
	if raw != nil {
		parsed, err := strconv.ParseInt(string(raw), 10, 64)
		if err != nil {
			return false, errors.Wrap(err, "failed to parse last reminder time")
		}
		last = parsed
	}
	if !due(last) {
		return false, nil
	}
	ok, appErr := s.api.KVCompareAndSet(key, raw, []byte(strconv.FormatInt(now, 10)))
	if appErr != nil {
		return false, errors.Wrap(appErr, "failed to save last reminder time")
	}
	return ok, nil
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
