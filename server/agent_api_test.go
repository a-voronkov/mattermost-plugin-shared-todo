package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ptr[T any](v T) *T { return &v }

func apiErr(t *testing.T, err error) *apiError {
	t.Helper()
	require.Error(t, err)
	ae, ok := asAPIError(err)
	require.True(t, ok, "expected an apiError, got %v", err)
	return ae
}

func findView(t *testing.T, todos []*TodoView, message string) *TodoView {
	t.Helper()
	for _, v := range todos {
		if v.Message == message {
			return v
		}
	}
	require.Failf(t, "todo not found", "no todo %q", message)
	return nil
}

func (f *fixture) stored(t *testing.T, id string) *Todo {
	t.Helper()
	list, err := f.store.GetChannelTodos(f.town.Id)
	require.NoError(t, err)
	todo, _ := list.Find(id)
	require.NotNil(t, todo, "todo %s not stored", id)
	return todo
}

func TestStatuses(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "work", AssigneeID: f.bob.Id})
	require.NoError(t, err)

	v, err := f.svc.SetStatus(f.bob.Id, f.town.Id, todo.ID, StatusInProgress, "")
	require.NoError(t, err)
	assert.Equal(t, StatusInProgress, v.Status)

	assert.Equal(t, http.StatusBadRequest, statusOf(t, func() error {
		_, e := f.svc.SetStatus(f.bob.Id, f.town.Id, todo.ID, StatusBlocked, "  ")
		return e
	}()), "blocked needs a reason")
	assert.Equal(t, http.StatusBadRequest, statusOf(t, func() error {
		_, e := f.svc.SetStatus(f.bob.Id, f.town.Id, todo.ID, StatusDone, "why")
		return e
	}()), "a reason only goes with blocked")
	assert.Equal(t, http.StatusBadRequest, statusOf(t, func() error {
		_, e := f.svc.SetStatus(f.bob.Id, f.town.Id, todo.ID, "paused", "")
		return e
	}()))

	v, err = f.svc.SetStatus(f.bob.Id, f.town.Id, todo.ID, StatusBlocked, " waiting for access ")
	require.NoError(t, err)
	assert.Equal(t, "waiting for access", v.BlockedReason)
	mine, _ := f.svc.Assigned(f.bob.Id)
	require.Len(t, mine, 1, "a blocked todo is still active")
	dms := f.api.dmsTo(f.alice.Id)
	require.NotEmpty(t, dms)
	assert.Contains(t, dms[len(dms)-1].Message, "as blocked")
	assert.Contains(t, dms[len(dms)-1].Message, "waiting for access")

	v, err = f.svc.SetStatus(f.bob.Id, f.town.Id, todo.ID, StatusInProgress, "")
	require.NoError(t, err)
	assert.Empty(t, v.BlockedReason, "the reason goes with the status")

	v, err = f.svc.SetStatus(f.bob.Id, f.town.Id, todo.ID, StatusCancelled, "")
	require.NoError(t, err)
	assert.Equal(t, f.bob.Id, v.CompletedBy)
	mine, _ = f.svc.Assigned(f.bob.Id)
	assert.Empty(t, mine, "a cancelled todo is closed")
	list, _ := f.svc.List(f.alice.Id, f.town.Id, false)
	assert.Empty(t, list.Todos)
	assert.Equal(t, 1, list.DoneCount)
	dms = f.api.dmsTo(f.alice.Id)
	assert.Contains(t, dms[len(dms)-1].Message, "cancelled a todo you created")

	// Reopen works from cancelled, and is a no-op on an active todo.
	v, err = f.svc.Reopen(f.alice.Id, f.town.Id, todo.ID)
	require.NoError(t, err)
	assert.Equal(t, StatusOpen, v.Status)
	_, err = f.svc.SetStatus(f.bob.Id, f.town.Id, todo.ID, StatusInProgress, "")
	require.NoError(t, err)
	v, err = f.svc.Reopen(f.alice.Id, f.town.Id, todo.ID)
	require.NoError(t, err)
	assert.Equal(t, StatusInProgress, v.Status)
}

func TestCancelledSubtasksDoNotCount(t *testing.T) {
	f := newFixture(t)
	resp, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "p", Message: ptr("parent"), AutoComplete: ptr(true)},
		{Op: opCreate, Ref: "a", ParentRef: "p", Message: ptr("a")},
		{Op: opCreate, Ref: "b", ParentRef: "p", Message: ptr("b")},
	})
	require.NoError(t, err)
	parent, a, b := resp.Refs["p"], resp.Refs["a"], resp.Refs["b"]

	_, err = f.svc.SetStatus(f.alice.Id, f.town.Id, b, StatusCancelled, "")
	require.NoError(t, err)
	list, _ := f.svc.List(f.alice.Id, f.town.Id, true)
	p := findView(t, list.Todos, "parent")
	assert.Equal(t, 1, p.SubtaskCount, "the cancelled subtask is not part of progress")
	assert.Equal(t, StatusOpen, p.Status)

	_, err = f.svc.Complete(f.alice.Id, f.town.Id, a)
	require.NoError(t, err)
	assert.Equal(t, StatusDone, f.stored(t, parent).Status, "every counted subtask is done")
	assert.True(t, f.stored(t, parent).AutoCompleted)

	// Reopening the cancelled one makes it count again and reopens the parent.
	_, err = f.svc.Reopen(f.alice.Id, f.town.Id, b)
	require.NoError(t, err)
	assert.Equal(t, StatusOpen, f.stored(t, parent).Status)

	// All subtasks cancelled: the parent is left for people to decide.
	_, err = f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opSetStatus, TodoID: a, Status: StatusCancelled},
		{Op: opSetStatus, TodoID: b, Status: StatusCancelled},
	})
	require.NoError(t, err)
	assert.Equal(t, StatusOpen, f.stored(t, parent).Status)
}

func TestRevisions(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "rev"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), todo.Revision)
	assert.Equal(t, f.alice.Id, todo.UpdatedBy)
	list, _ := f.svc.List(f.alice.Id, f.town.Id, false)
	rev := list.Revision

	v, err := f.svc.Update(f.bob.Id, f.town.Id, todo.ID, UpdateRequest{Message: ptr("rev 2")})
	require.NoError(t, err)
	assert.Equal(t, int64(2), v.Revision)
	assert.Equal(t, f.bob.Id, v.UpdatedBy)

	// A no-op changes nothing, not even the revisions.
	v, err = f.svc.Update(f.bob.Id, f.town.Id, todo.ID, UpdateRequest{Message: ptr("rev 2")})
	require.NoError(t, err)
	assert.Equal(t, int64(2), v.Revision)
	list, _ = f.svc.List(f.alice.Id, f.town.Id, false)
	assert.Equal(t, rev+1, list.Revision)

	// A stale expected revision is refused with the current todo; nothing changes.
	_, err = f.svc.Update(f.alice.Id, f.town.Id, todo.ID, UpdateRequest{Message: ptr("lost"), ExpectedRevision: ptr(int64(1))})
	ae := apiErr(t, err)
	assert.Equal(t, http.StatusConflict, ae.Status)
	assert.Equal(t, codeRevisionMismatch, ae.Code)
	require.NotNil(t, ae.View)
	assert.Equal(t, "rev 2", ae.View.Message)
	assert.Equal(t, int64(2), ae.View.Revision)
	assert.Equal(t, -1, ae.Operation, "single-todo endpoints do not name an operation")
	assert.Equal(t, "rev 2", f.stored(t, todo.ID).Message)

	_, err = f.svc.Complete(f.alice.Id, f.town.Id, todo.ID, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(3), f.stored(t, todo.ID).Revision)
	err = f.svc.Delete(f.alice.Id, f.town.Id, todo.ID, 2)
	assert.Equal(t, codeRevisionMismatch, apiErr(t, err).Code)
}

func TestAutomaticChangesBumpRevisions(t *testing.T) {
	f := newFixture(t)
	resp, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "p", Message: ptr("parent"), AutoComplete: ptr(true)},
		{Op: opCreate, Ref: "c", ParentRef: "p", Message: ptr("child")},
	})
	require.NoError(t, err)
	require.Len(t, resp.Todos, 2)

	done, err := f.svc.Batch(f.bob.Id, f.town.Id, []Operation{{Op: opSetStatus, TodoID: resp.Refs["c"], Status: StatusDone}})
	require.NoError(t, err)
	require.Len(t, done.Todos, 2, "the auto-completed parent is reported too")
	parent := f.stored(t, resp.Refs["p"])
	assert.Equal(t, int64(2), parent.Revision)
	assert.Equal(t, f.bob.Id, parent.UpdatedBy)
}

func TestBatchCreatesATree(t *testing.T) {
	f := newFixture(t)
	post := f.api.addPost(f.town, f.bob, "please do the release")
	resp, err := f.svc.Batch(f.bob.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "root", Message: ptr("Release"), AutoComplete: ptr(true), PostID: post.Id, ReplyToThread: true, ExternalRef: ptr("task-1"), AssigneeID: ptr(f.bob.Id)},
		{Op: opCreate, Ref: "build", ParentRef: "root", Message: ptr("Build"), Status: StatusInProgress, ExternalRef: ptr("task-1/build")},
		{Op: opCreate, Ref: "notes", ParentRef: "root", Message: ptr("Notes"), AssigneeID: ptr(f.alice.Id)},
		{Op: opCreate, Ref: "deep", ParentRef: "notes", Message: ptr("Proofread")},
	})
	require.NoError(t, err)
	require.Len(t, resp.Refs, 4)
	require.Len(t, resp.Todos, 4)
	assert.Equal(t, f.town.Id, resp.ChannelID)
	assert.NotZero(t, resp.Revision)

	root := f.stored(t, resp.Refs["root"])
	assert.True(t, root.AutoComplete)
	assert.Equal(t, post.Id, root.PostID)
	assert.Equal(t, resp.Refs["root"], f.stored(t, resp.Refs["notes"]).ParentID)
	assert.Equal(t, StatusInProgress, f.stored(t, resp.Refs["build"]).Status)

	tree, err := f.svc.Tree(f.alice.Id, f.town.Id, resp.Refs["root"])
	require.NoError(t, err)
	var order []string
	for _, v := range tree.Todos {
		order = append(order, v.Message)
	}
	assert.Equal(t, []string{"Release", "Build", "Notes", "Proofread"}, order, "depth-first, siblings in batch order")
	assert.Equal(t, 2, tree.Todos[0].SubtaskCount)

	// One thread reply for the whole tree; one DM to alice (bob assigned himself).
	var replies []*model.Post
	for _, p := range f.api.created {
		if p.RootId == post.Id {
			replies = append(replies, p)
		}
	}
	require.Len(t, replies, 1)
	assert.Contains(t, replies[0].Message, "added a todo from this thread", "only the root came from the post")
	require.Len(t, f.api.dmsTo(f.alice.Id), 1)
	assert.Empty(t, f.api.dmsTo(f.bob.Id))

	found, err := f.svc.Find(f.alice.Id, f.town.Id, "task-1", "")
	require.NoError(t, err)
	require.Len(t, found.Todos, 1)
	assert.Equal(t, resp.Refs["root"], found.Todos[0].ID)
	found, err = f.svc.Find(f.alice.Id, f.town.Id, "", post.Id)
	require.NoError(t, err)
	require.Len(t, found.Todos, 1)
}

func TestBatchIsAtomic(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "a", Message: ptr("a")},
		{Op: opCreate, Ref: "b", ParentRef: "a", Message: ptr("b")},
		{Op: opSetParent, TodoRef: "a", ParentRef: "b"},
	})
	ae := apiErr(t, err)
	assert.Equal(t, http.StatusBadRequest, ae.Status)
	assert.Equal(t, 2, ae.Operation)
	list, _ := f.svc.List(f.alice.Id, f.town.Id, true)
	assert.Empty(t, list.Todos, "nothing of a failed batch is stored")
	assert.Empty(t, f.api.eventsNamed(WSEventTodosChanged))

	for name, ops := range map[string][]Operation{
		"no operations":          {},
		"unknown op":             {{Op: "frobnicate"}},
		"field of another op":    {{Op: opCreate, Message: ptr("x"), TodoID: model.NewId()}},
		"status in update":       {{Op: opUpdate, TodoID: model.NewId(), Status: StatusDone}},
		"ref used twice":         {{Op: opCreate, Ref: "x", Message: ptr("1")}, {Op: opCreate, Ref: "x", Message: ptr("2")}},
		"forward ref":            {{Op: opCreate, Ref: "a", ParentRef: "b", Message: ptr("a")}, {Op: opCreate, Ref: "b", Message: ptr("b")}},
		"target and ref":         {{Op: opCreate, Ref: "a", Message: ptr("a")}, {Op: opDelete, TodoID: model.NewId(), TodoRef: "a"}},
		"revision of a new todo": {{Op: opCreate, Ref: "a", Message: ptr("a")}, {Op: opDelete, TodoRef: "a", ExpectedRevision: ptr(int64(1))}},
		"blocked without reason": {{Op: opCreate, Message: ptr("x"), Status: StatusBlocked}},
		"empty message":          {{Op: opCreate}},
		"assign without field":   {{Op: opAssign, TodoID: model.NewId()}},
	} {
		_, err = f.svc.Batch(f.alice.Id, f.town.Id, ops)
		assert.Equal(t, http.StatusBadRequest, statusOf(t, err), name)
	}
	ops := make([]Operation, maxBatchOperations+1)
	for i := range ops {
		ops[i] = Operation{Op: opCreate, Message: ptr("x")}
	}
	_, err = f.svc.Batch(f.alice.Id, f.town.Id, ops)
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))
}

func TestBatchCreateAndDeleteCancelOut(t *testing.T) {
	f := newFixture(t)
	resp, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "keep", Message: ptr("keep")},
		{Op: opCreate, Ref: "tmp", Message: ptr("tmp")},
		{Op: opDelete, TodoRef: "tmp"},
	})
	require.NoError(t, err)
	require.Len(t, resp.Todos, 1)
	assert.Empty(t, resp.DeletedIDs)
	list, _ := f.svc.List(f.alice.Id, f.town.Id, true)
	require.Len(t, list.Todos, 1)
}

func TestExternalRefIsUnique(t *testing.T) {
	f := newFixture(t)
	first, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "first", ExternalRef: " job-7 "})
	require.NoError(t, err)
	assert.Equal(t, "job-7", first.ExternalRef)

	_, err = f.svc.Create(f.bob.Id, f.town.Id, CreateRequest{Message: "again", ExternalRef: "job-7"})
	ae := apiErr(t, err)
	assert.Equal(t, codeExternalRefExists, ae.Code)
	require.NotNil(t, ae.View)
	assert.Equal(t, first.ID, ae.View.ID)

	other, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "other"})
	require.NoError(t, err)
	_, err = f.svc.Update(f.alice.Id, f.town.Id, other.ID, UpdateRequest{ExternalRef: ptr("job-7")})
	assert.Equal(t, codeExternalRefExists, apiErr(t, err).Code)

	// Clearing frees it.
	_, err = f.svc.Update(f.alice.Id, f.town.Id, first.ID, UpdateRequest{ExternalRef: ptr("")})
	require.NoError(t, err)
	_, err = f.svc.Update(f.alice.Id, f.town.Id, other.ID, UpdateRequest{ExternalRef: ptr("job-7")})
	require.NoError(t, err)
}

func TestBatchErrorsShowTheStoredTodo(t *testing.T) {
	f := newFixture(t)
	stored, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "stored", ExternalRef: "job-1"})
	require.NoError(t, err)

	// The same external_ref twice in one batch is the batch's own mistake: no todo to adopt.
	_, err = f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Message: ptr("a"), ExternalRef: ptr("job-2")},
		{Op: opCreate, Message: ptr("b"), ExternalRef: ptr("job-2")},
	})
	ae := apiErr(t, err)
	assert.Equal(t, http.StatusBadRequest, ae.Status)
	assert.Equal(t, 1, ae.Operation)
	assert.Nil(t, ae.View)

	// A conflict with a stored todo shows it as stored, not as the failed batch changed it.
	_, err = f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opSetStatus, TodoID: stored.ID, Status: StatusDone},
		{Op: opCreate, Message: ptr("again"), ExternalRef: ptr("job-1")},
	})
	ae = apiErr(t, err)
	assert.Equal(t, codeExternalRefExists, ae.Code)
	require.NotNil(t, ae.View)
	assert.Equal(t, stored.ID, ae.View.ID)
	assert.Equal(t, StatusOpen, ae.View.Status)
	assert.Equal(t, int64(1), ae.View.Revision)

	// Nor with subtasks the batch had added.
	_, err = f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, ParentID: ptr(stored.ID), Message: ptr("child")},
		{Op: opSetStatus, TodoID: stored.ID, Status: StatusInProgress, ExpectedRevision: ptr(int64(7))},
	})
	ae = apiErr(t, err)
	assert.Equal(t, codeRevisionMismatch, ae.Code)
	require.NotNil(t, ae.View)
	assert.Equal(t, 0, ae.View.SubtaskCount)
}

func TestBatchOrderAndRefsAfterDeletes(t *testing.T) {
	f := newFixture(t)
	resp, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "root", Message: ptr("root")},
		{Op: opCreate, Ref: "a", ParentRef: "root", Message: ptr("a")},
		{Op: opCreate, Ref: "b", ParentRef: "root", Message: ptr("b")},
		{Op: opDelete, TodoRef: "a"},
		{Op: opCreate, Ref: "c", ParentRef: "root", Message: ptr("c")},
	})
	require.NoError(t, err)
	assert.NotContains(t, resp.Refs, "a", "a deleted todo has no ref")
	tree, err := f.svc.Tree(f.alice.Id, f.town.Id, resp.Refs["root"])
	require.NoError(t, err)
	var order []string
	for _, v := range tree.Todos {
		order = append(order, v.Message)
		assert.LessOrEqual(t, v.CreateAt, f.clock, "nothing is created in the future")
	}
	assert.Equal(t, []string{"root", "b", "c"}, order)
}

func TestBatchRefOfADeletedTodoIsNotFound(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "p", Message: ptr("parent")},
		{Op: opDelete, TodoRef: "p"},
		{Op: opCreate, ParentRef: "p", Message: ptr("child")},
	})
	ae := apiErr(t, err)
	assert.Equal(t, 2, ae.Operation, "not created at the top level instead")
	list, _ := f.svc.List(f.alice.Id, f.town.Id, true)
	assert.Empty(t, list.Todos)
}

func TestBatchTodosComeAfterStoredSiblings(t *testing.T) {
	f := newFixture(t)
	f.svc.now = func() int64 { return f.clock } // everything within the same millisecond
	parent, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "parent"})
	require.NoError(t, err)
	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "first", ParentID: parent.ID})
	require.NoError(t, err)
	_, err = f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, ParentID: ptr(parent.ID), Message: ptr("second")},
		{Op: opCreate, ParentID: ptr(parent.ID), Message: ptr("third")},
	})
	require.NoError(t, err)
	tree, err := f.svc.Tree(f.alice.Id, f.town.Id, parent.ID)
	require.NoError(t, err)
	var order []string
	for _, v := range tree.Todos {
		order = append(order, v.Message)
	}
	assert.Equal(t, []string{"parent", "first", "second", "third"}, order)
}

func TestTimeNeverGoesBackInAChannel(t *testing.T) {
	f := newFixture(t)
	f.svc.now = func() int64 { return f.clock } // the clock stands still
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "first"})
	require.NoError(t, err)
	resp, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Message: ptr("a")},
		{Op: opCreate, Ref: "last", Message: ptr("b")},
	})
	require.NoError(t, err)
	last := resp.Refs["last"]
	created := f.stored(t, last).CreateAt
	require.Greater(t, created, f.clock, "created after the stored todo, so a little ahead of the clock")

	_, err = f.svc.Update(f.alice.Id, f.town.Id, last, UpdateRequest{Message: ptr("b2")})
	require.NoError(t, err)
	assert.GreaterOrEqual(t, f.stored(t, last).UpdateAt, created)
	entries, err := f.svc.History(f.alice.Id, f.town.Id, last)
	require.NoError(t, err)
	assert.Equal(t, historyUpdated, entries[0].Action)
	assert.Equal(t, historyCreated, entries[1].Action)
}

func TestNotificationsFitInAPost(t *testing.T) {
	f := newFixture(t)
	var ops []Operation
	for i := 0; i < 6; i++ {
		ops = append(ops, Operation{Op: opCreate, Message: ptr(strings.Repeat("x", MaxMessageLength)), AssigneeID: ptr(f.bob.Id)})
	}
	_, err := f.svc.Batch(f.alice.Id, f.town.Id, ops)
	require.NoError(t, err)
	dms := f.api.dmsTo(f.bob.Id)
	require.Len(t, dms, 1)
	assert.LessOrEqual(t, len([]rune(dms[0].Message)), maxPostRunes)
	assert.Contains(t, dms[0].Message, "assigned you 6 todos")
	assert.Contains(t, dms[0].Message, "more.")

	long := strings.Repeat("y", maxPostRunes+10)
	assert.Equal(t, maxPostRunes, len([]rune(fitPost(long))))
	assert.Equal(t, "short", fitPost("short"))
}

func TestDeleteKeepsMovedSubtasksFromPruning(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxDoneTodosPerChannel = json.RawMessage(`1`)
	resp, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "x", Message: ptr("x")},
		{Op: opCreate, Ref: "y", ParentRef: "x", Message: ptr("y"), Status: StatusDone},
	})
	require.NoError(t, err)
	// A later closed todo: one over the limit, and y (under an open parent) is not prunable yet.
	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "later", Status: StatusDone})
	require.NoError(t, err)
	// Deleting x moves y up; y is the oldest closed todo, but this request moved it.
	require.NoError(t, f.svc.Delete(f.alice.Id, f.town.Id, resp.Refs["x"]))
	moved := f.stored(t, resp.Refs["y"])
	assert.Empty(t, moved.ParentID)
}

func TestFindNeedsAFilter(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "any"})
	require.NoError(t, err)
	_, err = f.svc.Find(f.alice.Id, f.town.Id, "  ", "")
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))
}

func TestHistoryOfADeletedTodoKeepsExpiring(t *testing.T) {
	f := newFixture(t)
	id := model.NewId()
	require.NoError(t, f.store.AppendHistory(id, f.town.Id, HistoryEntry{Action: historyDeleted}, true))
	// The side effects of an earlier request, recorded late.
	require.NoError(t, f.store.AppendHistory(id, f.town.Id, HistoryEntry{Action: historyUpdated}, false))
	assert.Equal(t, int64(historyRetentionSeconds), f.api.expiry[historyKey(id)])
}

func TestHistoryAutoMeansNoOperationChangedIt(t *testing.T) {
	f := newFixture(t)
	resp, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "p", Message: ptr("parent"), AutoComplete: ptr(true)},
		{Op: opCreate, Ref: "c", ParentRef: "p", Message: ptr("child")},
	})
	require.NoError(t, err)
	parent, child := resp.Refs["p"], resp.Refs["c"]
	// Naming the parent without changing it does not make its auto-completion asked for.
	_, err = f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opSetStatus, TodoID: parent, Status: StatusOpen},
		{Op: opSetStatus, TodoID: child, Status: StatusDone},
	})
	require.NoError(t, err)
	entries, err := f.svc.History(f.alice.Id, f.town.Id, parent)
	require.NoError(t, err)
	assert.Equal(t, StatusDone, entries[0].Changes["status"].To)
	assert.True(t, entries[0].Auto)
}

func TestThreadRepliesAreGroupedPerRootPost(t *testing.T) {
	f := newFixture(t)
	root := f.api.addPost(f.town, f.alice, "plan")
	reply := f.api.addPost(f.town, f.bob, "and this")
	reply.RootId = root.Id
	_, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Message: ptr("from the root"), PostID: root.Id, ReplyToThread: true},
		{Op: opCreate, Message: ptr("from the reply"), PostID: reply.Id, ReplyToThread: true},
	})
	require.NoError(t, err)
	var replies []*model.Post
	for _, p := range f.api.created {
		if p.RootId == root.Id {
			replies = append(replies, p)
		}
	}
	require.Len(t, replies, 1)
	assert.Contains(t, replies[0].Message, "from the root")
	assert.Contains(t, replies[0].Message, "from the reply")
}

func TestHistory(t *testing.T) {
	f := newFixture(t)
	resp, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "p", Message: ptr("parent"), AutoComplete: ptr(true)},
		{Op: opCreate, Ref: "c", ParentRef: "p", Message: ptr("child"), AssigneeID: ptr(f.bob.Id)},
	})
	require.NoError(t, err)
	parent, child := resp.Refs["p"], resp.Refs["c"]
	_, err = f.svc.Update(f.bob.Id, f.town.Id, child, UpdateRequest{Result: ptr("https://example.com/pr/1")})
	require.NoError(t, err)
	_, err = f.svc.Complete(f.bob.Id, f.town.Id, child)
	require.NoError(t, err)

	entries, err := f.svc.History(f.alice.Id, f.town.Id, child)
	require.NoError(t, err)
	require.Len(t, entries, 3)
	assert.Equal(t, historyUpdated, entries[0].Action)
	assert.Equal(t, FieldChange{From: StatusOpen, To: StatusDone}, entries[0].Changes["status"])
	assert.Equal(t, "https://example.com/pr/1", entries[1].Changes["result"].To)
	assert.Equal(t, historyCreated, entries[2].Action)
	assert.Equal(t, f.bob.Id, entries[2].Changes["assignee_id"].To)

	entries, err = f.svc.History(f.alice.Id, f.town.Id, parent)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.True(t, entries[0].Auto, "the parent completed by itself")
	assert.Equal(t, f.bob.Id, entries[0].ActorID)

	require.NoError(t, f.svc.Delete(f.alice.Id, f.town.Id, parent))
	entries, err = f.svc.History(f.alice.Id, f.town.Id, parent)
	require.NoError(t, err, "history outlives the todo")
	assert.Equal(t, historyDeleted, entries[0].Action)
	assert.Equal(t, int64(historyRetentionSeconds), f.api.expiry[historyKey(parent)])
	entries, err = f.svc.History(f.alice.Id, f.town.Id, child)
	require.NoError(t, err)
	assert.True(t, entries[0].Auto, "moved up when its parent was deleted")
	assert.Equal(t, FieldChange{From: parent, To: ""}, entries[0].Changes["parent_id"])

	// Not readable from another channel, nor by a non-member.
	_, err = f.svc.History(f.alice.Id, f.dm.Id, child)
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
	_, err = f.svc.History(f.carol.Id, f.town.Id, child)
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
	_, err = f.svc.History(f.alice.Id, f.town.Id, model.NewId())
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
}

func TestHistoryIsCapped(t *testing.T) {
	f := newFixture(t)
	id := model.NewId()
	for i := 0; i < maxHistoryEntries+5; i++ {
		require.NoError(t, f.store.AppendHistory(id, f.town.Id, HistoryEntry{At: int64(i), Action: historyUpdated}, false))
	}
	_, entries, err := f.store.GetHistory(id)
	require.NoError(t, err)
	require.Len(t, entries, maxHistoryEntries)
	assert.Equal(t, int64(maxHistoryEntries+4), entries[0].At)
	assert.Equal(t, int64(5), entries[len(entries)-1].At)
}

func TestBatchSendsOneMessagePerRecipient(t *testing.T) {
	f := newFixture(t)
	ops := []Operation{}
	for _, m := range []string{"one", "two", "three"} {
		ops = append(ops, Operation{Op: opCreate, Message: ptr(m), AssigneeID: ptr(f.bob.Id)})
	}
	resp, err := f.svc.Batch(f.alice.Id, f.town.Id, ops)
	require.NoError(t, err)
	dms := f.api.dmsTo(f.bob.Id)
	require.Len(t, dms, 1)
	assert.Contains(t, dms[0].Message, "assigned you 3 todos")
	for _, m := range []string{"one", "two", "three"} {
		assert.Contains(t, dms[0].Message, "> "+m)
	}

	var complete []Operation
	for _, v := range resp.Todos {
		complete = append(complete, Operation{Op: opSetStatus, TodoID: v.ID, Status: StatusDone})
	}
	_, err = f.svc.Batch(f.bob.Id, f.town.Id, complete)
	require.NoError(t, err)
	dms = f.api.dmsTo(f.alice.Id)
	require.Len(t, dms, 1)
	assert.Contains(t, dms[0].Message, "completed 3 todos you created")

	events := f.api.eventsNamed(WSEventTodosChanged)
	last := events[len(events)-1].Payload
	assert.Equal(t, f.bob.Id, last["actor_id"])
	assert.Len(t, strings.Split(last["todo_ids"].(string), ","), 3)
	assert.Equal(t, "", last["deleted_ids"])
	var revs map[string]int64
	require.NoError(t, json.Unmarshal([]byte(last["revisions"].(string)), &revs))
	assert.Equal(t, int64(2), revs[resp.Todos[0].ID])
	list, _ := f.svc.List(f.alice.Id, f.town.Id, true)
	assert.Equal(t, list.Revision, last["channel_revision"])
	for _, v := range last {
		switch v.(type) {
		case string, int64:
		default:
			t.Errorf("payload value %v (%T) is not gob-safe", v, v)
		}
	}
}

func TestBotsCanBeAssignees(t *testing.T) {
	f := newFixture(t)
	agent := f.api.addUser("agent")
	agent.IsBot = true
	f.api.members[f.town.Id][agent.Id] = true
	f.api.members[f.town.Id][f.bot.Id] = true

	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "for the agent", AssigneeID: agent.Id})
	require.NoError(t, err)
	assert.Equal(t, agent.Id, todo.AssigneeID)
	_, err = f.svc.Assign(f.alice.Id, f.town.Id, todo.ID, f.bot.Id)
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err), "not the plugin's own bot")

	mine, err := f.svc.Assigned(agent.Id)
	require.NoError(t, err)
	require.Len(t, mine, 1)

	members, err := f.svc.Members(f.alice.Id, f.town.Id, "")
	require.NoError(t, err)
	var names []string
	for _, m := range members {
		names = append(names, m.Username)
		if m.Username == "agent" {
			assert.True(t, m.IsBot)
		}
	}
	assert.Contains(t, names, "agent")
	assert.NotContains(t, names, "shared-todo")

	// The agent works with its own token like anybody else.
	_, err = f.svc.SetStatus(agent.Id, f.town.Id, todo.ID, StatusInProgress, "")
	require.NoError(t, err)
}

func TestIdempotency(t *testing.T) {
	f := newFixture(t)
	router := newRouter(f.api, f.svc, f.store, f.svc.notifier)
	clock := int64(1_700_000_000_000)
	f.svc.now = func() int64 { return clock }

	do := func(key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/channels/"+f.town.Id+"/batch", strings.NewReader(body))
		req.Header.Set("Mattermost-User-ID", f.alice.Id)
		if key != "" {
			req.Header.Set(idempotencyHeader, key)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	body := `{"operations":[{"op":"create","ref":"r","message":"once"}]}`

	first := do("k1", body)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	again := do("k1", body)
	require.Equal(t, http.StatusOK, again.Code)
	assert.Equal(t, "true", again.Header().Get(idempotencyReplayed))
	assert.JSONEq(t, first.Body.String(), again.Body.String())
	list, _ := f.svc.List(f.alice.Id, f.town.Id, true)
	assert.Len(t, list.Todos, 1, "the retry did not run again")

	reused := do("k1", `{"operations":[{"op":"create","message":"other"}]}`)
	assert.Equal(t, http.StatusUnprocessableEntity, reused.Code)
	assert.Contains(t, reused.Body.String(), codeIdempotencyKeyReused)

	// Other users' keys are separate.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/channels/"+f.town.Id+"/batch", strings.NewReader(body))
	req.Header.Set("Mattermost-User-ID", f.bob.Id)
	req.Header.Set(idempotencyHeader, "k1")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, rec.Header().Get(idempotencyReplayed))

	// A conflict is not recorded: the retry runs again.
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "taken", ExternalRef: "x"})
	require.NoError(t, err)
	conflictBody := `{"operations":[{"op":"create","message":"dup","external_ref":"x"}]}`
	assert.Equal(t, http.StatusConflict, do("k2", conflictBody).Code)
	assert.Equal(t, http.StatusConflict, do("k2", conflictBody).Code)
	assert.Empty(t, do("k2", conflictBody).Header().Get(idempotencyReplayed))

	// Nor is any other error: nothing was stored, and the cause may go away.
	invalid := `{"operations":[{"op":"create","message":""}]}`
	assert.Equal(t, http.StatusBadRequest, do("k4", invalid).Code)
	retried := do("k4", invalid)
	assert.Equal(t, http.StatusBadRequest, retried.Code)
	assert.Empty(t, retried.Header().Get(idempotencyReplayed))
	assert.Equal(t, http.StatusOK, do("k4", body).Code, "the key was released, so another body may use it")

	// A claim whose request is still running answers in_progress, until its lease ends.
	key := idempotencyKeyPrefix + hash(f.alice.Id, http.MethodPost, "/api/v1/channels/"+f.town.Id+"/batch", "k3")[:40]
	pending, _ := json.Marshal(&idemRecord{State: idemPending, Fingerprint: hash("", body), LeaseUntil: clock + 1000})
	require.Nil(t, f.api.KVSet(key, pending)) // *model.AppError: a typed nil is not a nil error
	busy := do("k3", body)
	assert.Equal(t, http.StatusConflict, busy.Code)
	assert.Contains(t, busy.Body.String(), codeInProgress)
	clock += 2000
	assert.Equal(t, http.StatusOK, do("k3", body).Code, "a dead claim is taken over")

	// A dead claim is taken over by a different body too: nothing was recorded for it.
	key = idempotencyKeyPrefix + hash(f.alice.Id, http.MethodPost, "/api/v1/channels/"+f.town.Id+"/batch", "k5")[:40]
	pending, _ = json.Marshal(&idemRecord{State: idemPending, Fingerprint: hash("", "something else"), LeaseUntil: clock - 1})
	require.Nil(t, f.api.KVSet(key, pending))
	assert.Equal(t, http.StatusOK, do("k5", body).Code)

	assert.Equal(t, http.StatusBadRequest, do(strings.Repeat("k", maxIdempotencyKeyRunes+1), body).Code)
}

func TestHTTPAgentRoutes(t *testing.T) {
	f := newFixture(t)
	router := newRouter(f.api, f.svc, f.store, f.svc.notifier)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/channels/"+f.town.Id+path, strings.NewReader(body))
		req.Header.Set("Mattermost-User-ID", f.alice.Id)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	rec := do(http.MethodPost, "/batch", `{"operations":[{"op":"create","ref":"r","message":"root","external_ref":"e1"},{"op":"create","parent_ref":"r","message":"leaf"}]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var batch BatchResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &batch))
	root := batch.Refs["r"]

	rec = do(http.MethodPost, "/batch", `{"operations":[{"op":"set_status","todo_id":"`+root+`","status":"blocked"}]}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.JSONEq(t, `{"error":"a blocked todo needs a \"blocked_reason\"","operation":0}`, rec.Body.String())

	rec = do(http.MethodPost, "/todos/"+root+"/status", `{"status":"blocked","blocked_reason":"waiting","expected_revision":1}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = do(http.MethodPost, "/todos/"+root+"/status", `{"status":"done","expected_revision":1}`)
	require.Equal(t, http.StatusConflict, rec.Code)
	var conflictBody struct {
		Code string    `json:"code"`
		Todo *TodoView `json:"todo"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &conflictBody))
	assert.Equal(t, codeRevisionMismatch, conflictBody.Code)
	assert.Equal(t, int64(2), conflictBody.Todo.Revision)
	assert.Equal(t, StatusBlocked, conflictBody.Todo.Status)

	assert.Equal(t, http.StatusBadRequest, do(http.MethodPost, "/todos/"+root+"/status", `{}`).Code)
	// A misspelled field is refused, not ignored: here it would skip the revision check.
	rec = do(http.MethodPatch, "/todos/"+root, `{"message":"renamed","expected_revison":1}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "expected_revison")
	assert.Equal(t, http.StatusBadRequest, do(http.MethodPatch, "/todos/"+root, `{"message":"a"} {"message":"b"}`).Code)
	rec = do(http.MethodPost, "/batch", `{"operations":[{"op":"set_status","todo_id":"`+root+`","status":"done","expected_revison":1}]}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	// A field of another operation is refused even with its zero value.
	rec = do(http.MethodPost, "/batch", `{"operations":[{"op":"update","todo_id":"`+root+`","message":"x","status":""}]}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), `\"status\" is not a field of the update operation`)
	assert.Equal(t, http.StatusOK, do(http.MethodPost, "/todos/"+root+"/complete", `{"expected_revision":2}`).Code)
	assert.Equal(t, http.StatusConflict, do(http.MethodPost, "/todos/"+root+"/reopen", `{"expected_revision":2}`).Code)

	rec = do(http.MethodGet, "/todos/"+root+"/tree", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var tree ListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &tree))
	require.Len(t, tree.Todos, 2)
	assert.Equal(t, http.StatusNotFound, do(http.MethodGet, "/todos/"+model.NewId()+"/tree", "").Code)

	rec = do(http.MethodGet, "/todos?external_ref=e1", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var found ListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &found))
	require.Len(t, found.Todos, 1, "found though it is done")

	rec = do(http.MethodGet, "/todos/"+root+"/history", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"action":"created"`)

	assert.Equal(t, http.StatusBadRequest, do(http.MethodDelete, "/todos/"+root+"?expected_revision=x", "").Code)
	assert.Equal(t, http.StatusConflict, do(http.MethodDelete, "/todos/"+root+"?expected_revision=1", "").Code)
	assert.Equal(t, http.StatusNoContent, do(http.MethodDelete, "/todos/"+root+"?expected_revision=3", "").Code)
}
