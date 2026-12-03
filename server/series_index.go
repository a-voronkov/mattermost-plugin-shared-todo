package main

import (
	"encoding/json"

	"github.com/pkg/errors"
)

// seriesIndexKey is the scheduler's index of the channels that have series.
const seriesIndexKey = "rec_idx"

// seriesIndexEntry is the scheduler's hint about one channel: the earliest next_at of its
// series, and the revision of the channel list it was taken from.
type seriesIndexEntry struct {
	NextAt int64 `json:"next_at"`
	Rev    int64 `json:"rev"`
}

// seriesIndex is the stored index. It is a hint, never the truth: the series in the channel's
// list are. An entry that is too early costs the scheduler one read; one that is too late, or
// missing, would delay occurrences, which is what the rules of LowerSeriesIndex and
// SetSeriesIndex prevent. Rev grows with every write, so a compare-and-set based on an older
// read always fails.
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
// SetSeriesIndex. It never raises an entry. nextAt 0 (nothing due) changes nothing.
func (s *Store) LowerSeriesIndex(channelID string, nextAt int64) error {
	if nextAt <= 0 {
		return nil
	}
	return s.updateSeriesIndex(func(channels map[string]seriesIndexEntry) (bool, error) {
		entry, ok := channels[channelID]
		if ok && entry.NextAt > 0 && entry.NextAt <= nextAt {
			return false, nil
		}
		entry.NextAt = nextAt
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

// SetSeriesIndex sets the channel's entry from its stored list, as read or written: its
// earliest next_at, or no entry when nothing is due. It is ignored when the entry was taken
// from a newer revision of the list, so a slow writer never replaces a newer state with an
// older one; the same revision is accepted, since it describes the same list.
func (s *Store) SetSeriesIndex(channelID string, list *ChannelTodos) error {
	nextAt := earliestNextAt(list)
	return s.updateSeriesIndex(func(channels map[string]seriesIndexEntry) (bool, error) {
		entry, ok := channels[channelID]
		if ok && entry.Rev > list.Rev {
			return false, nil
		}
		if nextAt == 0 {
			if !ok {
				return false, nil
			}
			delete(channels, channelID)
			return true, nil
		}
		if ok && entry == (seriesIndexEntry{NextAt: nextAt, Rev: list.Rev}) {
			return false, nil
		}
		channels[channelID] = seriesIndexEntry{NextAt: nextAt, Rev: list.Rev}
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
