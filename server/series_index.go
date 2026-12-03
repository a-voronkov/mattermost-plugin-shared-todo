package main

import (
	"encoding/json"
	"time"

	"github.com/pkg/errors"
)

// seriesIndexKey is the scheduler's index of the channels that have series.
const seriesIndexKey = "rec_idx"

// idleIndexTTL is how long an entry with nothing due stays in the index before it is removed.
// No write of a series lasts nearly this long, so one that lowered the entry before it was
// found idle has long committed, and the sweeps since have read what it stored.
const idleIndexTTL = 24 * time.Hour

// seriesIndexEntry is the scheduler's hint about one channel: the earliest next_at of its
// series (0: nothing due), and the revision of the channel list it was taken from. IdleSince is
// when NextAt last became 0.
type seriesIndexEntry struct {
	NextAt    int64 `json:"next_at"`
	Rev       int64 `json:"rev"`
	IdleSince int64 `json:"idle_since,omitempty"`
}

// seriesIndex is the stored index. It is a hint, never the truth: the series in the channel's
// list are. An entry that is too early costs the scheduler one read; one that is too late
// delays occurrences until the next hourly sweep, which reads every channel of the index; a
// missing entry would delay them for good, since nothing reads a channel the index does not
// have. So:
//
//   - a write that may make a series due earlier lowers the entry before it stores the list
//     (LowerSeriesIndex), and sets it from what it stored afterwards (SetSeriesIndex);
//   - an entry is never removed when its channel has nothing due, only marked idle, and an
//     idle entry is removed only after idleIndexTTL without a lowering. A writer that read the
//     list before another one lowered the entry can therefore raise it, which the second
//     writer's own SetSeriesIndex corrects (or, if that fails, the next sweep), but never make
//     the scheduler lose the channel.
//
// Rev grows with every write, so a compare-and-set based on an older read always fails.
type seriesIndex struct {
	Rev      int64                       `json:"rev"`
	Channels map[string]seriesIndexEntry `json:"channels"`
}

func (s *Store) getSeriesIndex() (*seriesIndex, []byte, error) {
	raw, appErr := s.api.KVGet(seriesIndexKey)
	if appErr != nil {
		return nil, nil, errors.Wrap(appErr, "failed to load the series index")
	}
	index := &seriesIndex{}
	if raw != nil {
		if err := json.Unmarshal(raw, index); err != nil {
			return nil, nil, errors.Wrap(err, "failed to decode the series index")
		}
	}
	if index.Channels == nil {
		index.Channels = map[string]seriesIndexEntry{}
	}
	return index, raw, nil
}

// GetSeriesIndex returns the index entries by channel id.
func (s *Store) GetSeriesIndex() (map[string]seriesIndexEntry, error) {
	index, _, err := s.getSeriesIndex()
	if err != nil {
		return nil, err
	}
	return index.Channels, nil
}

// updateSeriesIndex applies fn to the index and stores it atomically; fn reports whether it
// changed anything, and nothing is written if not.
func (s *Store) updateSeriesIndex(fn func(channels map[string]seriesIndexEntry) (bool, error)) error {
	for i := 0; i < storeRetries; i++ {
		contentionPause(i)
		index, raw, err := s.getSeriesIndex()
		if err != nil {
			return err
		}
		changed, err := fn(index.Channels)
		if err != nil || !changed {
			return err
		}
		index.Rev++
		updated, err := json.Marshal(index)
		if err != nil {
			return errors.Wrap(err, "failed to encode the series index")
		}
		ok, appErr := s.api.KVCompareAndSet(seriesIndexKey, raw, updated)
		if appErr != nil {
			return errors.Wrap(appErr, "failed to save the series index")
		}
		if ok {
			return nil
		}
	}
	return errStoreContention
}

// LowerSeriesIndex makes sure the scheduler looks at the channel no later than nextAt. It is
// called before a write that may make a series due earlier (or give a channel its first
// series), so that the scheduler cannot miss it even if the request dies before
// SetSeriesIndex. It never raises an entry, and an idle one is idle no more. nextAt 0 (nothing
// due) changes nothing.
func (s *Store) LowerSeriesIndex(channelID string, nextAt int64) error {
	if nextAt <= 0 {
		return nil
	}
	return s.updateSeriesIndex(func(channels map[string]seriesIndexEntry) (bool, error) {
		entry, ok := channels[channelID]
		if ok && entry.NextAt > 0 && entry.NextAt <= nextAt {
			return false, nil
		}
		entry.NextAt, entry.IdleSince = nextAt, 0
		channels[channelID] = entry
		return true, nil
	})
}

// earliestNextAt is the earliest next_at of the list's series, 0 if none is due ever again.
func earliestNextAt(list *ChannelTodos) int64 {
	var earliest int64
	for _, sr := range list.Series {
		if sr.NextAt > 0 && (earliest == 0 || sr.NextAt < earliest) {
			earliest = sr.NextAt
		}
	}
	return earliest
}

// SetSeriesIndex sets the channel's entry from its stored list, as read or written at now: its
// earliest next_at. When nothing is due the entry is marked idle, and removed once it has been
// idle for idleIndexTTL (see seriesIndex); a channel without an entry gets none. It is ignored
// when the entry was taken from a newer revision of the list, so a slow writer never replaces
// a newer state with an older one; the same revision is accepted, since it describes the same
// list.
func (s *Store) SetSeriesIndex(channelID string, list *ChannelTodos, now int64) error {
	nextAt := earliestNextAt(list)
	return s.updateSeriesIndex(func(channels map[string]seriesIndexEntry) (bool, error) {
		entry, ok := channels[channelID]
		if ok && entry.Rev > list.Rev {
			return false, nil
		}
		next := seriesIndexEntry{NextAt: nextAt, Rev: list.Rev}
		if nextAt == 0 {
			if !ok {
				return false, nil
			}
			next.IdleSince = now
			if entry.NextAt == 0 && entry.IdleSince > 0 {
				if now-entry.IdleSince >= idleIndexTTL.Milliseconds() {
					delete(channels, channelID)
					return true, nil
				}
				next.IdleSince = entry.IdleSince
			}
		}
		if ok && entry == next {
			return false, nil
		}
		channels[channelID] = next
		return true, nil
	})
}

// DropSeriesIndex removes the channel's entry: the channel itself is gone.
func (s *Store) DropSeriesIndex(channelID string) error {
	return s.updateSeriesIndex(func(channels map[string]seriesIndexEntry) (bool, error) {
		if _, ok := channels[channelID]; !ok {
			return false, nil
		}
		delete(channels, channelID)
		return true, nil
	})
}
