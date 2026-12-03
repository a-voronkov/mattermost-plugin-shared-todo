package main

import (
	"errors"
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
	if err = sc.store.SetSeriesIndex(channelID, list, now); err != nil {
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
// again as a skip, which may grow the list (see change.bookkeeping), so the series moves on
// instead of failing every minute. Other failures (the store, a lookup, a series edited during
// every attempt) leave the series as it was, for the next tick.
func (s *Service) fireSeries(channelID, seriesID string, now int64) error {
	channel, err := s.channel(channelID)
	if err != nil {
		return err
	}
	botID := s.notifier.botID()
	for attempt := 1; ; attempt++ {
		list, err := s.store.GetChannelTodos(channelID)
		if err != nil {
			return err
		}
		current, _ := list.FindSeries(seriesID)
		if current == nil || !seriesDue(current, now) {
			return nil
		}
		var plan *instancePlan
		reason := ""
		if channel.DeleteAt != 0 {
			reason = skipChannelArchived
		} else if plan, err = s.planInstance(channel, current); err != nil {
			return err
		}
		ch, err := s.apply(botID, channel, nil, fireHook(seriesID, now, plan, botID, reason))
		if errors.Is(err, errSeriesChanged) && attempt < maxInstanceAttempts {
			continue
		}
		if _, final := asAPIError(err); final && plan != nil {
			s.api.LogError("Failed to store a recurring todo; skipping the occurrence", "channel_id", channelID, "series_id", seriesID, "err", err.Error())
			ch, err = s.apply(botID, channel, nil, fireHook(seriesID, now, nil, botID, skipError))
		}
		if err != nil {
			return err
		}
		s.afterApply(botID, channel, ch)
		return nil
	}
}

// fireHook is the write of fireSeries: it creates the instance planned outside the write from
// the series as this attempt reads it, or skips the occurrence for reason (with plan nil and no
// reason, for skipError). Every attempt decides again from the list it read: a reason found by
// an attempt that lost the compare-and-set race may no longer hold.
func fireHook(seriesID string, now int64, plan *instancePlan, actorID, reason string) applyHook {
	return func(ch *change) error {
		sr, _ := ch.list.FindSeries(seriesID)
		if sr == nil || !seriesDue(sr, now) {
			return errUnchanged
		}
		if plan != nil && sr.AssigneeID != plan.checkedAssignee {
			return errSeriesChanged
		}
		why := reason
		if plan == nil && why == "" {
			why = skipError
		}
		rec, err := NewRecurrence(sr.Schedule)
		if err != nil {
			// Stored data that does not compile again: stop the series rather than retry it
			// every minute. Editing its schedule starts it again.
			sr.NextAt, sr.LastAt, sr.LastSkippedAt, sr.LastSkipReason = 0, sr.NextAt, sr.NextAt, skipError
			ch.bookkeeping = true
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

		if why == "" {
			if prev, _ := ch.list.Find(sr.LastTodoID); prev != nil && prev.IsOpen() {
				why = skipPreviousActive
			} else if open, _ := ch.list.Counts(); open >= MaxOpenTodosPerChannel {
				why = skipTooManyTodos
			}
		}
		if why != "" {
			sr.LastSkippedAt, sr.LastSkipReason = occurrence, why
			ch.bookkeeping = true
			return nil
		}
		op := instanceOp(sr, plan, occurrence)
		if err := ch.create(op, actorID); err != nil {
			return err
		}
		sr.LastTodoID = op.newID
		return nil
	}
}
