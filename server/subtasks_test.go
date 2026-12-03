package main

import (
	"net/http"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (f *fixture) create(t *testing.T, msg, parentID string) *TodoView {
	t.Helper()
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: msg, ParentID: parentID})
	require.NoError(t, err)
	return todo
}

func (f *fixture) get(t *testing.T, id string) *TodoView {
	t.Helper()
	resp, err := f.svc.List(f.alice.Id, f.town.Id, true)
	require.NoError(t, err)
	for _, td := range resp.Todos {
		if td.ID == id {
			return td
		}
	}
	t.Fatalf("todo %s not found", id)
	return nil
}

func (f *fixture) setAuto(t *testing.T, id string, on bool) {
	t.Helper()
	_, err := f.svc.Update(f.alice.Id, f.town.Id, id, UpdateRequest{AutoComplete: &on})
	require.NoError(t, err)
}

func TestSubtaskCounts(t *testing.T) {
	f := newFixture(t)
	parent := f.create(t, "parent", "")
	a := f.create(t, "a", parent.ID)
	f.create(t, "b", parent.ID)
	assert.Equal(t, parent.ID, a.ParentID)

	_, err := f.svc.Complete(f.alice.Id, f.town.Id, a.ID)
	require.NoError(t, err)

	p := f.get(t, parent.ID)
	assert.Equal(t, 2, p.SubtaskCount)
	assert.Equal(t, 1, p.SubtaskDoneCount)
	assert.Equal(t, StatusOpen, p.Status, "without AutoComplete the parent stays open")
}

func TestAutoCompleteCascadesUpAndReopens(t *testing.T) {
	f := newFixture(t)
	root := f.create(t, "root", "")
	mid := f.create(t, "mid", root.ID)
	leaf1 := f.create(t, "leaf1", mid.ID)
	leaf2 := f.create(t, "leaf2", mid.ID)
	f.setAuto(t, root.ID, true)
	f.setAuto(t, mid.ID, true)

	_, err := f.svc.Complete(f.bob.Id, f.town.Id, leaf1.ID)
	require.NoError(t, err)
	assert.True(t, f.get(t, mid.ID).IsOpen())

	_, err = f.svc.Complete(f.bob.Id, f.town.Id, leaf2.ID)
	require.NoError(t, err)
	m := f.get(t, mid.ID)
	assert.Equal(t, StatusDone, m.Status)
	assert.True(t, m.AutoCompleted)
	assert.Equal(t, f.bob.Id, m.CompletedBy)
	assert.Equal(t, StatusDone, f.get(t, root.ID).Status, "completion cascades to the root")

	// Reopening a leaf reopens the auto-completed ancestors.
	_, err = f.svc.Reopen(f.bob.Id, f.town.Id, leaf2.ID)
	require.NoError(t, err)
	assert.True(t, f.get(t, mid.ID).IsOpen())
	assert.True(t, f.get(t, root.ID).IsOpen())
	assert.False(t, f.get(t, root.ID).AutoCompleted)
}

func TestManuallyCompletedParentIsNotReopened(t *testing.T) {
	f := newFixture(t)
	parent := f.create(t, "parent", "")
	child := f.create(t, "child", parent.ID)
	f.setAuto(t, parent.ID, true)

	_, err := f.svc.Complete(f.alice.Id, f.town.Id, child.ID)
	require.NoError(t, err)
	_, err = f.svc.Reopen(f.alice.Id, f.town.Id, child.ID) // parent auto-completed, then reopened
	require.NoError(t, err)
	require.True(t, f.get(t, parent.ID).IsOpen())

	// A person completes the parent while the child is open; it stays done.
	_, err = f.svc.Complete(f.alice.Id, f.town.Id, parent.ID)
	require.NoError(t, err)
	f.create(t, "another", parent.ID)
	assert.Equal(t, StatusDone, f.get(t, parent.ID).Status)
}

func TestAutoCompleteFlagAppliesImmediately(t *testing.T) {
	f := newFixture(t)
	parent := f.create(t, "parent", "")
	child := f.create(t, "child", parent.ID)
	_, err := f.svc.Complete(f.alice.Id, f.town.Id, child.ID)
	require.NoError(t, err)
	assert.True(t, f.get(t, parent.ID).IsOpen())

	f.setAuto(t, parent.ID, true)
	assert.Equal(t, StatusDone, f.get(t, parent.ID).Status, "turning the flag on with all subtasks done completes the todo")

	// Adding an open subtask reopens an auto-completed parent.
	f.create(t, "new", parent.ID)
	assert.True(t, f.get(t, parent.ID).IsOpen())
}

func TestAutoCompleteWithoutSubtasksDoesNothing(t *testing.T) {
	f := newFixture(t)
	lonely := f.create(t, "lonely", "")
	f.setAuto(t, lonely.ID, true)
	assert.True(t, f.get(t, lonely.ID).IsOpen())
}

func TestAutoCompletedParentNotifiesAssignee(t *testing.T) {
	f := newFixture(t)
	parent, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "parent", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	child := f.create(t, "child", parent.ID)
	f.setAuto(t, parent.ID, true)

	mine, _ := f.svc.Assigned(f.bob.Id)
	require.Len(t, mine, 1)

	_, err = f.svc.Complete(f.bob.Id, f.town.Id, child.ID)
	require.NoError(t, err)
	mine, _ = f.svc.Assigned(f.bob.Id)
	assert.Empty(t, mine, "the auto-completed parent leaves the assignee's list")

	var assignedEvents int
	for _, e := range f.api.eventsNamed(WSEventAssignedChanged) {
		if e.Broadcast.UserId == f.bob.Id {
			assignedEvents++
		}
	}
	assert.GreaterOrEqual(t, assignedEvents, 2)
}

func TestSetParentValidation(t *testing.T) {
	f := newFixture(t)
	a := f.create(t, "a", "")
	b := f.create(t, "b", a.ID)
	c := f.create(t, "c", b.ID)

	_, err := f.svc.SetParent(f.alice.Id, f.town.Id, a.ID, c.ID)
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err), "cycle")
	_, err = f.svc.SetParent(f.alice.Id, f.town.Id, a.ID, a.ID)
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err), "self")
	_, err = f.svc.SetParent(f.alice.Id, f.town.Id, a.ID, model.NewId())
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err), "unknown parent")

	// Moving c to the root, then under a.
	moved, err := f.svc.SetParent(f.alice.Id, f.town.Id, c.ID, "")
	require.NoError(t, err)
	assert.Empty(t, moved.ParentID)
	moved, err = f.svc.SetParent(f.alice.Id, f.town.Id, c.ID, a.ID)
	require.NoError(t, err)
	assert.Equal(t, a.ID, moved.ParentID)
	assert.Equal(t, 2, f.get(t, a.ID).SubtaskCount)

	// A todo of another channel cannot be a parent.
	other := f.api.addChannel(f.team, model.ChannelTypeOpen, "other", f.alice)
	foreign, err := f.svc.Create(f.alice.Id, other.Id, CreateRequest{Message: "foreign"})
	require.NoError(t, err)
	_, err = f.svc.SetParent(f.alice.Id, f.town.Id, c.ID, foreign.ID)
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))
}

func TestMaxTreeDepth(t *testing.T) {
	f := newFixture(t)
	parentID := ""
	var ids []string
	for i := 0; i < MaxTreeDepth; i++ {
		td := f.create(t, "level", parentID)
		ids = append(ids, td.ID)
		parentID = td.ID
	}
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "too deep", ParentID: parentID})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))

	// Moving a two-level subtree under a level-9 todo would make 11 levels.
	small := f.create(t, "small", "")
	f.create(t, "small child", small.ID)
	_, err = f.svc.SetParent(f.alice.Id, f.town.Id, small.ID, ids[MaxTreeDepth-2])
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))
	_, err = f.svc.SetParent(f.alice.Id, f.town.Id, small.ID, ids[MaxTreeDepth-3])
	assert.NoError(t, err)
}

func TestMovingSubtasksReconcilesBothParents(t *testing.T) {
	f := newFixture(t)
	p1 := f.create(t, "p1", "")
	p2 := f.create(t, "p2", "")
	done := f.create(t, "done", p1.ID)
	open := f.create(t, "open", p1.ID)
	f.setAuto(t, p1.ID, true)
	f.setAuto(t, p2.ID, true)
	_, err := f.svc.Complete(f.alice.Id, f.town.Id, done.ID)
	require.NoError(t, err)
	require.True(t, f.get(t, p1.ID).IsOpen())

	// Moving the open subtask away leaves p1 with only done subtasks: p1 completes.
	_, err = f.svc.SetParent(f.alice.Id, f.town.Id, open.ID, p2.ID)
	require.NoError(t, err)
	assert.Equal(t, StatusDone, f.get(t, p1.ID).Status)
	assert.True(t, f.get(t, p2.ID).IsOpen())

	// Moving it back reopens p1.
	_, err = f.svc.SetParent(f.alice.Id, f.town.Id, open.ID, p1.ID)
	require.NoError(t, err)
	assert.True(t, f.get(t, p1.ID).IsOpen())
}

func TestDeletingParentLiftsSubtasks(t *testing.T) {
	f := newFixture(t)
	root := f.create(t, "root", "")
	mid := f.create(t, "mid", root.ID)
	leaf := f.create(t, "leaf", mid.ID)

	require.NoError(t, f.svc.Delete(f.alice.Id, f.town.Id, mid.ID))
	assert.Equal(t, root.ID, f.get(t, leaf.ID).ParentID)
	assert.Equal(t, 1, f.get(t, root.ID).SubtaskCount)

	// Deleting the last open subtask of an auto parent whose other subtasks are done completes it.
	other := f.create(t, "other", root.ID)
	_, err := f.svc.Complete(f.alice.Id, f.town.Id, leaf.ID)
	require.NoError(t, err)
	f.setAuto(t, root.ID, true)
	require.True(t, f.get(t, root.ID).IsOpen())
	require.NoError(t, f.svc.Delete(f.alice.Id, f.town.Id, other.ID))
	assert.Equal(t, StatusDone, f.get(t, root.ID).Status)
}

func TestPruneKeepsTreesInUse(t *testing.T) {
	list := &ChannelTodos{Todos: []*Todo{
		{ID: "open-parent", Status: StatusOpen},
		{ID: "done-child", ParentID: "open-parent", Status: StatusDone, CompletedAt: 1},
		{ID: "done-parent", Status: StatusDone, CompletedAt: 2},
		{ID: "done-grandchild", ParentID: "done-parent", Status: StatusDone, CompletedAt: 3},
		{ID: "lone", Status: StatusDone, CompletedAt: 4},
	}}
	removed := list.PruneDone(0, nil)
	var ids []string
	for _, r := range removed {
		ids = append(ids, r.ID)
	}
	// done-child (parent open) and done-parent (has a subtask) stay.
	assert.ElementsMatch(t, []string{"done-grandchild", "lone"}, ids)
	assert.Len(t, list.Todos, 3)
}

func TestNoOpRequestsPublishNothing(t *testing.T) {
	f := newFixture(t)
	todo := f.create(t, "x", "")
	before := len(f.api.events)
	_, err := f.svc.Reopen(f.alice.Id, f.town.Id, todo.ID)
	require.NoError(t, err)
	_, err = f.svc.SetParent(f.alice.Id, f.town.Id, todo.ID, "")
	require.NoError(t, err)
	_, err = f.svc.Assign(f.alice.Id, f.town.Id, todo.ID, "")
	require.NoError(t, err)
	assert.Equal(t, before, len(f.api.events))
}
