package main

import (
	"net/http"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Inject at the KV boundary without replacing the store's repair or retry behavior.
type assignmentRepairEdgeAPI struct {
	MattermostAPI
	getErrors map[string]*model.AppError
	casKey    string
	casError  *model.AppError
	beforeGet func(string)
}

func (a *assignmentRepairEdgeAPI) KVGet(key string) ([]byte, *model.AppError) {
	if a.beforeGet != nil {
		a.beforeGet(key)
	}
	if appErr := a.getErrors[key]; appErr != nil {
		return nil, appErr
	}
	return a.MattermostAPI.KVGet(key)
}

func (a *assignmentRepairEdgeAPI) KVCompareAndSet(key string, oldValue, newValue []byte) (bool, *model.AppError) {
	if key == a.casKey {
		return false, a.casError
	}
	return a.MattermostAPI.KVCompareAndSet(key, oldValue, newValue)
}

func TestChannelListSurvivesAssignmentCASAPIError(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "still visible", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	require.Nil(t, f.api.KVDelete(assignedKey(f.bob.Id)))
	f.store.api = &assignmentRepairEdgeAPI{
		MattermostAPI: f.api,
		casKey:        assignedKey(f.bob.Id),
		casError:      model.NewAppError("test", "index write unavailable", nil, "", http.StatusInternalServerError),
	}
	eventsBefore := len(f.api.events)

	resp, err := f.svc.List(f.bob.Id, f.town.Id, false)
	require.NoError(t, err)
	require.Len(t, resp.Todos, 1)
	assert.Equal(t, todo.ID, resp.Todos[0].ID)
	assert.Len(t, f.api.events, eventsBefore, "a failed index write must not acknowledge a repair")
	raw, appErr := f.api.KVGet(assignedKey(f.bob.Id))
	require.Nil(t, appErr)
	assert.Nil(t, raw, "the failed repair does not invent a persisted index")

	f.store.api = f.api
	_, err = f.svc.List(f.bob.Id, f.town.Id, false)
	require.NoError(t, err)
	mine, err := f.svc.Assigned(f.bob.Id)
	require.NoError(t, err)
	require.Len(t, mine, 1)
	assert.Equal(t, todo.ID, mine[0].ID)
}

func TestChannelListReturnsFallbackChannelReadError(t *testing.T) {
	f := newFixture(t)
	f.store.api = &assignmentRepairEdgeAPI{
		MattermostAPI: f.api,
		getErrors: map[string]*model.AppError{
			assignedKey(f.bob.Id): model.NewAppError("test", "index read unavailable", nil, "", http.StatusInternalServerError),
			channelKey(f.town.Id): model.NewAppError("test", "channel read unavailable", nil, "", http.StatusInternalServerError),
		},
	}

	resp, err := f.svc.List(f.bob.Id, f.town.Id, false)
	require.ErrorContains(t, err, "channel read unavailable", "the authoritative fallback error must propagate")
	assert.Nil(t, resp)
	assert.Empty(t, f.api.events)
}

func TestChannelIndexRepairReadsIndexBeforeChannel(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "completed concurrently", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	require.Nil(t, f.api.KVDelete(assignedKey(f.bob.Id)))
	a := &assignmentRepairEdgeAPI{MattermostAPI: f.api}
	f.store.api = a
	a.beforeGet = func(key string) {
		if key != assignedKey(f.bob.Id) {
			return
		}
		a.beforeGet = nil
		// The mutation and its sync finish just before repair reads the index. If repair
		// had already read the channel, it could now CAS an obsolete open ref back in.
		writer := NewStore(f.api)
		_, updateErr := writer.UpdateChannelTodos(f.town.Id, func(list *ChannelTodos) error {
			list.Todos[0].setStatus(StatusDone, "", f.clock, f.alice.Id, false)
			return nil
		})
		require.NoError(t, updateErr)
		require.NoError(t, writer.SyncAssignments(f.bob.Id, f.town.Id, todo.ID))
	}

	list, repaired, err := f.store.ReconcileChannelAssignments(f.bob.Id, f.town.Id)
	require.NoError(t, err)
	require.Len(t, list.Todos, 1)
	assert.Equal(t, StatusDone, list.Todos[0].Status)
	assert.False(t, repaired, "the successful mutation already left the index correct")
	refs, err := f.store.GetAssignments(f.bob.Id)
	require.NoError(t, err)
	assert.Empty(t, refs, "repair must not restore the obsolete open ref")
}
