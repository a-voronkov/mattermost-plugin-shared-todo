package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Faults are limited to the secondary index: the authoritative write still succeeds.
type assignmentRepairAPI struct {
	MattermostAPI
	failCASKey string
	failGetKey string
	reads      map[string]int
	writes     map[string]int
}

func (a *assignmentRepairAPI) KVGet(key string) ([]byte, *model.AppError) {
	a.reads[key]++
	if key == a.failGetKey {
		return nil, model.NewAppError("test", "injected index read failure", nil, "", http.StatusInternalServerError)
	}
	return a.MattermostAPI.KVGet(key)
}

func (a *assignmentRepairAPI) KVCompareAndSet(key string, oldValue, newValue []byte) (bool, *model.AppError) {
	a.writes[key]++
	if key == a.failCASKey {
		return false, nil
	}
	return a.MattermostAPI.KVCompareAndSet(key, oldValue, newValue)
}

func observeAssignmentRepair(f *fixture) *assignmentRepairAPI {
	a := &assignmentRepairAPI{MattermostAPI: f.api, reads: map[string]int{}, writes: map[string]int{}}
	f.store.api = a
	return a
}

func TestChannelListRepairsFailedAssignmentSyncAfterRestart(t *testing.T) {
	f := newFixture(t)
	a := observeAssignmentRepair(f)
	a.failCASKey = assignedKey(f.bob.Id)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "must not disappear", AssigneeID: f.bob.Id})
	require.NoError(t, err, "the channel write succeeds despite index contention")
	assert.Equal(t, storeRetries, a.writes[a.failCASKey])
	mine, err := f.svc.Assigned(f.bob.Id)
	require.NoError(t, err)
	assert.Empty(t, mine, "reproduce issue #2: the add never reached the index")

	// Recovery depends only on persisted channel data, not a process-local failure queue.
	f.store = NewStore(f.api)
	notifier := NewNotifier(f.api, func() string { return f.bot.Id })
	f.svc = NewService(f.api, f.store, notifier, func() *configuration { return f.cfg })
	eventsBefore := len(f.api.eventsNamed(WSEventAssignedChanged))
	todoEventsBefore := len(f.api.eventsNamed(WSEventTodosChanged))
	postsBefore := len(f.api.created)
	historyBefore, _ := f.api.KVGet(historyKey(todo.ID))

	resp, err := f.svc.List(f.bob.Id, f.town.Id, false)
	require.NoError(t, err)
	require.Len(t, resp.Todos, 1)
	assert.Equal(t, todo.ID, resp.Todos[0].ID)
	mine, err = f.svc.Assigned(f.bob.Id)
	require.NoError(t, err)
	require.Len(t, mine, 1)
	assert.Equal(t, todo.ID, mine[0].ID)
	assert.Equal(t, postsBefore, len(f.api.created), "repair sends no DM or thread reply")
	assert.Len(t, f.api.eventsNamed(WSEventTodosChanged), todoEventsBefore)
	events := f.api.eventsNamed(WSEventAssignedChanged)
	require.Len(t, events, eventsBefore+1)
	assert.Equal(t, f.bob.Id, events[len(events)-1].Broadcast.UserId)
	historyAfter, _ := f.api.KVGet(historyKey(todo.ID))
	assert.Equal(t, historyBefore, historyAfter, "repair does not edit todo history")

	// The existing daily summary consumes the repaired Assigned result.
	reminder := NewReminder(f.api, f.store, notifier, f.svc)
	reminder.MaybeSend(f.bob.Id, mine, 0)
	dms := f.api.dmsTo(f.bob.Id)
	require.NotEmpty(t, dms)
	assert.Contains(t, dms[len(dms)-1].Message, todo.Message)
}

func TestChannelIndexRepairRemovesStaleRefsAndPreservesOtherScopes(t *testing.T) {
	f := newFixture(t)
	active, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "active", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	blocked, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "blocked", AssigneeID: f.bob.Id, Status: StatusBlocked, BlockedReason: "waiting"})
	require.NoError(t, err)
	progressing, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "working", AssigneeID: f.bob.Id, Status: StatusInProgress})
	require.NoError(t, err)
	done, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "done", AssigneeID: f.bob.Id, Status: StatusDone})
	require.NoError(t, err)
	cancelled, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "cancelled", AssigneeID: f.bob.Id, Status: StatusCancelled})
	require.NoError(t, err)
	otherUser, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "alice", AssigneeID: f.alice.Id})
	require.NoError(t, err)
	aliceBefore, _ := f.api.KVGet(assignedKey(f.alice.Id))
	otherChannel := AssignmentRef{ChannelID: f.dm.Id, TodoID: active.ID}
	stale := []AssignmentRef{
		otherChannel,
		{ChannelID: f.town.Id, TodoID: active.ID},
		{ChannelID: f.town.Id, TodoID: active.ID},
		{ChannelID: f.town.Id, TodoID: done.ID},
		{ChannelID: f.town.Id, TodoID: cancelled.ID},
		{ChannelID: f.town.Id, TodoID: otherUser.ID},
		{ChannelID: f.town.Id, TodoID: model.NewId()},
	}
	raw, err := json.Marshal(&assignmentIndex{Rev: 17, Refs: stale})
	require.NoError(t, err)
	require.Nil(t, f.api.KVSet(assignedKey(f.bob.Id), raw))

	_, err = f.svc.List(f.bob.Id, f.town.Id, true)
	require.NoError(t, err)
	refs, err := f.store.GetAssignments(f.bob.Id)
	require.NoError(t, err)
	assert.ElementsMatch(t, []AssignmentRef{
		otherChannel,
		{ChannelID: f.town.Id, TodoID: active.ID},
		{ChannelID: f.town.Id, TodoID: blocked.ID},
		{ChannelID: f.town.Id, TodoID: progressing.ID},
	}, refs)
	aliceAfter, _ := f.api.KVGet(assignedKey(f.alice.Id))
	assert.Equal(t, aliceBefore, aliceAfter)
}

func TestHealthyChannelListDoesNotRewriteIndexOrNotify(t *testing.T) {
	for _, assigned := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "assigned"}[assigned], func(t *testing.T) {
			f := newFixture(t)
			if assigned {
				_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", AssigneeID: f.bob.Id})
				require.NoError(t, err)
			}
			a := observeAssignmentRepair(f)
			eventsBefore := len(f.api.events)
			before, _ := f.api.KVGet(assignedKey(f.bob.Id))
			for i := 0; i < 2; i++ {
				_, err := f.svc.List(f.bob.Id, f.town.Id, false)
				require.NoError(t, err)
			}
			assert.Equal(t, 2, a.reads[assignedKey(f.bob.Id)])
			assert.Equal(t, 2, a.reads[channelKey(f.town.Id)])
			assert.Zero(t, a.writes[assignedKey(f.bob.Id)])
			after, _ := f.api.KVGet(assignedKey(f.bob.Id))
			assert.Equal(t, before, after)
			assert.Len(t, f.api.events, eventsBefore)
		})
	}
}

func TestChannelListStillWorksWhenIndexRepairFailsAndRetriesLater(t *testing.T) {
	for _, failure := range []string{"contention", "read", "corrupt"} {
		t.Run(failure, func(t *testing.T) {
			f := newFixture(t)
			todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", AssigneeID: f.bob.Id})
			require.NoError(t, err)
			require.Nil(t, f.api.KVDelete(assignedKey(f.bob.Id)))
			a := observeAssignmentRepair(f)
			switch failure {
			case "contention":
				a.failCASKey = assignedKey(f.bob.Id)
			case "read":
				a.failGetKey = assignedKey(f.bob.Id)
			case "corrupt":
				require.Nil(t, f.api.KVSet(assignedKey(f.bob.Id), []byte("not json")))
			}
			before := len(f.api.events)
			resp, err := f.svc.List(f.bob.Id, f.town.Id, false)
			require.NoError(t, err)
			require.Len(t, resp.Todos, 1)
			assert.Equal(t, todo.ID, resp.Todos[0].ID)
			assert.Len(t, f.api.events, before, "failed repair emits no success event")
			a.failCASKey, a.failGetKey = "", ""
			if failure == "corrupt" {
				require.Nil(t, f.api.KVDelete(assignedKey(f.bob.Id)))
			}
			_, err = f.svc.List(f.bob.Id, f.town.Id, false)
			require.NoError(t, err)
			mine, err := f.svc.Assigned(f.bob.Id)
			require.NoError(t, err)
			require.Len(t, mine, 1)
			assert.Equal(t, todo.ID, mine[0].ID)
		})
	}
}

func TestUnauthorizedChannelListCannotRepairIndex(t *testing.T) {
	f := newFixture(t)
	a := observeAssignmentRepair(f)
	_, err := f.svc.List(f.carol.Id, f.town.Id, false)
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
	assert.Empty(t, a.reads)
	assert.Empty(t, a.writes)
}

func TestChannelIndexRepairReloadsChannelAfterCASConflict(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	require.Nil(t, f.api.KVDelete(assignedKey(f.bob.Id)))

	f.api.beforeCAS = func(key string) {
		require.Equal(t, assignedKey(f.bob.Id), key)
		// A concurrent completion wins. Its sync writes a revision even though the index
		// is already empty, invalidating the repair based on the earlier open snapshot.
		_, updateErr := f.store.UpdateChannelTodos(f.town.Id, func(list *ChannelTodos) error {
			list.Todos[0].setStatus(StatusDone, "", f.clock, f.alice.Id, false)
			return nil
		})
		require.NoError(t, updateErr)
		require.NoError(t, f.store.SyncAssignments(f.bob.Id, f.town.Id, todo.ID))
		require.NoError(t, f.store.AddAssignment(f.bob.Id, AssignmentRef{ChannelID: f.dm.Id, TodoID: "unrelated"}))
	}
	list, _, err := f.store.ReconcileChannelAssignments(f.bob.Id, f.town.Id)
	require.NoError(t, err)
	assert.Equal(t, StatusDone, list.Todos[0].Status)
	refs, err := f.store.GetAssignments(f.bob.Id)
	require.NoError(t, err)
	assert.Equal(t, []AssignmentRef{{ChannelID: f.dm.Id, TodoID: "unrelated"}}, refs)
}
