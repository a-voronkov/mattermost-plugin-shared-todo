package main

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// schedulerFixture is a fixture whose clock only moves when the test moves it.
func schedulerFixture(t *testing.T) (*fixture, *Scheduler) {
	t.Helper()
	f := newFixture(t)
	f.svc.now = func() int64 { return f.clock }
	return f, NewScheduler(f.api, f.store, f.svc)
}

func (f *fixture) newSeries(t *testing.T, req CreateSeriesRequest) *SeriesView {
	t.Helper()
	if req.Message == "" {
		req.Message = "water the plants"
	}
	if req.Schedule.Freq == "" {
		req.Schedule = dailyAt9UTC()
	}
	sr, err := f.svc.CreateSeries(f.alice.Id, f.town.Id, req)
	require.NoError(t, err)
	return sr
}

func TestSchedulerCreatesOneInstancePerOccurrence(t *testing.T) {
	f, sc := schedulerFixture(t)
	sr := f.newSeries(t, CreateSeriesRequest{AssigneeID: f.bob.Id})

	f.clock = nov15at9 - 1000
	sc.Tick()
	assert.Empty(t, f.instances(t, sr.ID), "not yet")

	f.clock = nov15at9 + 30_000
	sc.Tick()
	instances := f.instances(t, sr.ID)
	require.Len(t, instances, 1)
	instance := instances[0]
	assert.Equal(t, nov15at9, instance.OccurrenceAt)
	assert.Equal(t, "water the plants", instance.Message)
	assert.Equal(t, f.alice.Id, instance.CreatorID)
	assert.Equal(t, f.bob.Id, instance.AssigneeID)
	assert.Equal(t, f.bot.Id, instance.UpdatedBy, "the plugin's bot created it")

	stored := f.storedSeries(t, sr.ID)
	assert.Equal(t, nov15at9+day, stored.NextAt)
	assert.Equal(t, nov15at9, stored.LastAt)
	assert.Equal(t, instance.ID, stored.LastTodoID)
	assert.Equal(t, int64(1), stored.Revision, "bookkeeping is not a revision")
	assert.Equal(t, nov15at9+day, f.index(t)[f.town.Id].NextAt)

	dms := f.api.dmsTo(f.bob.Id)
	require.Len(t, dms, 1)
	assert.Contains(t, dms[0].Message, "It is time for a recurring todo")
	assert.NotEmpty(t, f.api.eventsNamed(WSEventTodosChanged))

	history, err := f.svc.History(f.alice.Id, f.town.Id, instance.ID)
	require.NoError(t, err)
	assert.Equal(t, f.bot.Id, history[len(history)-1].ActorID)

	// A second tick, or a second node, at the same time finds nothing due.
	sc.Tick()
	require.NoError(t, f.svc.fireSeries(f.town.Id, sr.ID, f.clock))
	assert.Len(t, f.instances(t, sr.ID), 1)
}

func TestSchedulerRemindsTheCreatorToo(t *testing.T) {
	f, sc := schedulerFixture(t)
	f.newSeries(t, CreateSeriesRequest{AssigneeID: f.alice.Id})
	f.clock = nov15at9
	sc.Tick()
	assert.Len(t, f.api.dmsTo(f.alice.Id), 1, "the time has come, even for the one who set it up")
}

func TestSchedulerSkipsWhileThePreviousIsOpen(t *testing.T) {
	f, sc := schedulerFixture(t)
	sr := f.newSeries(t, CreateSeriesRequest{})
	f.clock = nov15at9
	sc.Tick()
	first := f.instances(t, sr.ID)[0]

	f.clock = nov15at9 + day
	sc.Tick()
	assert.Len(t, f.instances(t, sr.ID), 1)
	stored := f.storedSeries(t, sr.ID)
	assert.Equal(t, nov15at9+day, stored.LastAt)
	assert.Equal(t, nov15at9+day, stored.LastSkippedAt)
	assert.Equal(t, skipPreviousActive, stored.LastSkipReason)
	assert.Equal(t, nov15at9+2*day, stored.NextAt)
	view, err := f.svc.GetSeries(f.alice.Id, f.town.Id, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, first.ID, view.ActiveInstanceID)

	// Closed: the next occurrence creates the next instance. Three days of downtime later,
	// the missed occurrences make one instance, for the latest of them.
	_, err = f.svc.Complete(f.bob.Id, f.town.Id, first.ID)
	require.NoError(t, err)
	f.clock = nov15at9 + 5*day + 5*60*60*1000
	sc.Tick()
	instances := f.instances(t, sr.ID)
	require.Len(t, instances, 2)
	assert.Equal(t, nov15at9+5*day, instances[0].OccurrenceAt)
	assert.Equal(t, nov15at9+6*day, f.storedSeries(t, sr.ID).NextAt)
}

func TestSchedulerSkipsInAnArchivedChannel(t *testing.T) {
	f, sc := schedulerFixture(t)
	sr := f.newSeries(t, CreateSeriesRequest{})
	f.town.DeleteAt = 1
	f.clock = nov15at9
	sc.Tick()
	assert.Empty(t, f.instances(t, sr.ID))
	assert.Equal(t, skipChannelArchived, f.storedSeries(t, sr.ID).LastSkipReason)
	assert.Equal(t, nov15at9+day, f.storedSeries(t, sr.ID).NextAt)
}

func TestSchedulerSkipsAFullChannel(t *testing.T) {
	f, sc := schedulerFixture(t)
	sr := f.newSeries(t, CreateSeriesRequest{})
	for batch := 0; batch < MaxOpenTodosPerChannel/maxBatchOperations; batch++ {
		ops := make([]Operation, maxBatchOperations)
		for i := range ops {
			ops[i] = Operation{Op: opCreate, Message: ptr(fmt.Sprintf("todo %d-%d", batch, i))}
		}
		_, err := f.svc.Batch(f.alice.Id, f.town.Id, ops)
		require.NoError(t, err)
	}
	f.clock = nov15at9
	sc.Tick()
	assert.Empty(t, f.instances(t, sr.ID))
	assert.Equal(t, skipTooManyTodos, f.storedSeries(t, sr.ID).LastSkipReason)
}

func TestSchedulerCreatesUnassignedWhenTheAssigneeLeft(t *testing.T) {
	f, sc := schedulerFixture(t)
	sr := f.newSeries(t, CreateSeriesRequest{AssigneeID: f.bob.Id})
	delete(f.api.members[f.town.Id], f.bob.Id)
	f.clock = nov15at9
	sc.Tick()
	instances := f.instances(t, sr.ID)
	require.Len(t, instances, 1)
	assert.Empty(t, instances[0].AssigneeID)
}

func TestSchedulerLeavesPausedSeries(t *testing.T) {
	f, sc := schedulerFixture(t)
	sr := f.newSeries(t, CreateSeriesRequest{})
	_, err := f.svc.SetSeriesPaused(f.alice.Id, f.town.Id, sr.ID, true)
	require.NoError(t, err)
	f.clock = nov15at9 + 3*day
	sc.Tick()
	assert.Empty(t, f.instances(t, sr.ID))

	// Resumed: what was missed while paused is not created.
	resumed, err := f.svc.SetSeriesPaused(f.alice.Id, f.town.Id, sr.ID, false)
	require.NoError(t, err)
	assert.Equal(t, nov15at9+4*day, resumed.NextAt)
	sc.Tick()
	assert.Empty(t, f.instances(t, sr.ID))
}

func TestSchedulerFinishesASeries(t *testing.T) {
	f, sc := schedulerFixture(t)
	schedule := dailyAt9UTC()
	schedule.Until = "2023-11-15"
	sr := f.newSeries(t, CreateSeriesRequest{Schedule: schedule})
	f.clock = nov15at9
	sc.Tick()
	assert.Len(t, f.instances(t, sr.ID), 1)
	assert.Zero(t, f.storedSeries(t, sr.ID).NextAt, "no occurrence left")
	assert.NotContains(t, f.index(t), f.town.Id)
}

func TestSchedulerSweepRepairsALateIndexEntry(t *testing.T) {
	f, sc := schedulerFixture(t)
	sr := f.newSeries(t, CreateSeriesRequest{})
	f.clock = nov15at9 - 30*60*1000
	sc.Tick() // the first tick sweeps, then not again for an hour

	// A request that died between storing a series and indexing it leaves the entry late.
	list, err := f.store.GetChannelTodos(f.town.Id)
	require.NoError(t, err)
	raw, err := json.Marshal(seriesIndex{Rev: 99, Channels: map[string]seriesIndexEntry{
		f.town.Id: {NextAt: nov15at9 + 30*day, Rev: list.Rev},
	}})
	require.NoError(t, err)
	require.Nil(t, f.api.KVSet(seriesIndexKey, raw))

	f.clock = nov15at9
	sc.Tick()
	assert.Empty(t, f.instances(t, sr.ID), "the index says nothing is due yet")

	f.clock += sweepInterval.Milliseconds()
	sc.Tick()
	assert.Len(t, f.instances(t, sr.ID), 1, "the hourly sweep read the channel anyway")
	assert.Equal(t, nov15at9+day, f.index(t)[f.town.Id].NextAt)
}

func TestSeriesIndexNeverGoesBackInRevision(t *testing.T) {
	f := newFixture(t)
	newer := &ChannelTodos{Rev: 5, Series: []*Series{{ID: "a", NextAt: 100}}}
	older := &ChannelTodos{Rev: 4, Series: []*Series{{ID: "a", NextAt: 900}}}
	require.NoError(t, f.store.SetSeriesIndex(f.town.Id, newer))
	require.NoError(t, f.store.SetSeriesIndex(f.town.Id, older))
	assert.Equal(t, seriesIndexEntry{NextAt: 100, Rev: 5}, f.index(t)[f.town.Id])

	require.NoError(t, f.store.LowerSeriesIndex(f.town.Id, 500))
	assert.Equal(t, int64(100), f.index(t)[f.town.Id].NextAt, "lowering never raises")
	require.NoError(t, f.store.LowerSeriesIndex(f.town.Id, 50))
	assert.Equal(t, int64(50), f.index(t)[f.town.Id].NextAt)
	require.NoError(t, f.store.LowerSeriesIndex(f.dm.Id, 70))
	assert.Equal(t, int64(70), f.index(t)[f.dm.Id].NextAt, "a channel's first series is indexed")

	require.NoError(t, f.store.SetSeriesIndex(f.town.Id, &ChannelTodos{Rev: 6}))
	assert.NotContains(t, f.index(t), f.town.Id, "nothing due")
}

func TestOldChannelValuesHaveNoSeries(t *testing.T) {
	f := newFixture(t)
	require.Nil(t, f.api.KVSet(channelKey(f.town.Id), []byte(`{"rev":3,"todos":[]}`)))
	list, err := f.store.GetChannelTodos(f.town.Id)
	require.NoError(t, err)
	assert.Nil(t, list.Series)
	raw, err := json.Marshal(list)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "series")
}
