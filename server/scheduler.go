package main

import (
	"net/http"
	"runtime/debug"
	"sort"
	"sync"
	"time"
)

// sweepInterval is how often the scheduler re-reads every channel of its index, repairing an
// entry left too late by a request that died between storing a series and indexing it.
const sweepInterval = time.Hour

// Scheduler creates the instances of recurring series when their occurrences come. Tick runs
// once a minute on one node of the cluster (see Plugin.OnActivate).
type Scheduler struct {
	api     MattermostAPI
	store   *Store
	service *Service

	mu        sync.Mutex
	lastSweep int64
}

// NewScheduler creates a Scheduler.
func NewScheduler(api MattermostAPI, store *Store, service *Service) *Scheduler {
	return &Scheduler{api: api, store: store, service: service}
}

// Tick fires every series that is due. It never panics: a bug in one tick must not take the
// plugin down, and the next tick tries again.
func (sc *Scheduler) Tick() {
	defer func() {
		if x := recover(); x != nil {
			sc.api.LogError("Recovered from a panic in the recurring todo scheduler", "error", x, "stack", string(debug.Stack()))
		}
	}()
	sc.mu.Lock()
	defer sc.mu.Unlock()

	now := sc.service.now()
	index, err := sc.store.GetSeriesIndex()
	if err != nil {
		sc.api.LogError("Failed to load the series index", "err", err.Error())
		return
	}
	sweep := now-sc.lastSweep >= sweepInterval.Milliseconds()
	channelIDs := make([]string, 0, len(index))
	for channelID, entry := range index {
		if sweep || (entry.NextAt > 0 && entry.NextAt <= now) {
			channelIDs = append(channelIDs, channelID)
		}
	}
	// Earliest first: when a tick runs long, the most overdue channels are not the ones waiting.
	sort.Slice(channelIDs, func(i, j int) bool {
		a, b := index[channelIDs[i]], index[channelIDs[j]]
		if a.NextAt != b.NextAt {
			return a.NextAt < b.NextAt
		}
		return channelIDs[i] < channelIDs[j]
	})
	for _, channelID := range channelIDs {
		sc.runChannel(channelID, now)
	}
	if sweep {
		sc.lastSweep = now
	}
}

// runChannel fires the channel's due series, one write each, so that one series that cannot
// be stored does not hold back the others; then it sets the channel's index entry from the
// stored list, which also corrects an entry that was too early or too late.
func (sc *Scheduler) runChannel(channelID string, now int64) {
	list, err := sc.store.GetChannelTodos(channelID)
	if err != nil {
		sc.api.LogError("Failed to load a channel of the series index", "channel_id", channelID, "err", err.Error())
		return
	}
	for _, sr := range list.Series {
		if !seriesDue(sr, now) {
			continue
		}
		if err = sc.service.fireSeries(channelID, sr.ID, now); err != nil {
			if ae, ok := asAPIError(err); ok && ae.Status == http.StatusNotFound {
				// The channel itself is gone (deleted for good): nothing will ever be created there.
				if derr := sc.store.DropSeriesIndex(channelID); derr != nil {
					sc.api.LogWarn("Failed to drop a deleted channel from the series index", "channel_id", channelID, "err", derr.Error())
				}
				return
			}
			sc.api.LogError("Failed to create a recurring todo", "channel_id", channelID, "series_id", sr.ID, "err", err.Error())
		}
	}
	if list, err = sc.store.GetChannelTodos(channelID); err != nil {
		sc.api.LogError("Failed to reload a channel of the series index", "channel_id", channelID, "err", err.Error())
		return
	}
	if err = sc.store.SetSeriesIndex(channelID, list); err != nil {
		sc.api.LogError("Failed to update the series index", "channel_id", channelID, "err", err.Error())
	}
}

// seriesDue reports whether the series has an occurrence to handle at now.
func seriesDue(sr *Series, now int64) bool {
	return !sr.Paused && sr.NextAt > 0 && sr.NextAt <= now
}

// fireSeries handles the series' due occurrence in one write: it creates the instance, or
// records why it skipped it, and moves the series to its next occurrence. Everything is
// re-checked inside the write, so a series fired twice (two nodes, a retry) yields one instance.
//
// A write that fails for good (an apiError: the list would grow past its size limit) is done
// again as a skip, so the series moves on instead of failing every minute. Other failures
// (the store, a lookup) leave the series as it was, for the next tick.
func (s *Service) fireSeries(channelID, seriesID string, now int64) error {
	channel, err := s.channel(channelID)
	if err != nil {
		return err
	}
	list, err := s.store.GetChannelTodos(channelID)
	if err != nil {
		return err
	}
	current, _ := list.FindSeries(seriesID)
	if current == nil || !seriesDue(current, now) {
		return nil
	}
	botID := s.notifier.botID()
	var op *preparedOp
	reason := ""
	if channel.DeleteAt != 0 {
		reason = skipChannelArchived
	} else {
		assigneeID, aerr := s.instanceAssignee(channel, current)
		if aerr != nil {
			return aerr
		}
		op = s.instanceOp(current, assigneeID, 0)
	}
	ch, err := s.apply(botID, channel, nil, fireHook(seriesID, now, op, botID, reason))
	if _, final := asAPIError(err); final && op != nil {
		s.api.LogError("Failed to store a recurring todo; skipping the occurrence", "channel_id", channelID, "series_id", seriesID, "err", err.Error())
		ch, err = s.apply(botID, channel, nil, fireHook(seriesID, now, nil, botID, skipError))
	}
	if err != nil {
		return err
	}
	s.afterApply(botID, channel, ch)
	return nil
}

// fireHook is the write of fireSeries. With op nil, the occurrence is skipped for reason.
func fireHook(seriesID string, now int64, op *preparedOp, actorID, reason string) applyHook {
	return func(ch *change) error {
		sr, _ := ch.list.FindSeries(seriesID)
		if sr == nil || !seriesDue(sr, now) {
			return errUnchanged
		}
		rec, err := NewRecurrence(sr.Schedule)
		if err != nil {
			// Stored data that does not compile again: stop the series rather than retry it
			// every minute. Editing its schedule starts it again.
			sr.NextAt, sr.LastSkippedAt, sr.LastSkipReason = 0, sr.NextAt, skipError
			return nil
		}
		at := time.UnixMilli(now)
		// The latest occurrence that has come: after a downtime, one instance for all that
		// were missed, not one each.
		occurrence := sr.NextAt
		if latest, ok := rec.LatestAtOrBefore(at); ok && latest.UnixMilli() > occurrence {
			occurrence = latest.UnixMilli()
		}
		sr.LastAt = occurrence
		sr.NextAt = 0
		if next, ok := rec.NextAfter(at); ok {
			sr.NextAt = next.UnixMilli()
		}

		if op == nil && reason == "" {
			reason = skipError
		}
		if reason == "" {
			if prev, _ := ch.list.Find(sr.LastTodoID); prev != nil && prev.IsOpen() {
				reason = skipPreviousActive
			} else if open, _ := ch.list.Counts(); open >= MaxOpenTodosPerChannel {
				reason = skipTooManyTodos
			}
		}
		if reason != "" {
			sr.LastSkippedAt, sr.LastSkipReason = occurrence, reason
			return nil
		}
		op.occurrenceAt = occurrence
		if err := ch.create(op, actorID); err != nil {
			return err
		}
		sr.LastTodoID = op.newID
		return nil
	}
}
