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

// addAgent adds a bot that is a member of town.
func (f *fixture) addAgent(t *testing.T) *model.User {
	t.Helper()
	agent := f.api.addUser("agent")
	agent.IsBot = true
	f.api.members[f.town.Id][agent.Id] = true
	return agent
}

func TestBotCreatesATodoForSomeone(t *testing.T) {
	f := newFixture(t)
	agent := f.addAgent(t)

	todo, err := f.svc.Create(agent.Id, f.town.Id, CreateRequest{Message: "for alice", CreatorID: f.alice.Id})
	require.NoError(t, err)
	assert.Equal(t, f.alice.Id, todo.CreatorID)
	assert.Equal(t, agent.Id, todo.CreatedVia)
	assert.True(t, todo.CanDelete, "the bot that created it may delete it")

	// Alice, its creator, may delete it too, and hears when it is done.
	list, err := f.svc.List(f.alice.Id, f.town.Id, false)
	require.NoError(t, err)
	assert.True(t, findView(t, list.Todos, "for alice").CanDelete)
	_, err = f.svc.Complete(agent.Id, f.town.Id, todo.ID)
	require.NoError(t, err)
	assert.Len(t, f.api.dmsTo(f.alice.Id), 1)

	// History says who it was created for, and through whom.
	entries, err := f.svc.History(f.alice.Id, f.town.Id, todo.ID)
	require.NoError(t, err)
	created := entries[len(entries)-1]
	assert.Equal(t, agent.Id, created.ActorID)
	assert.Equal(t, f.alice.Id, created.Changes["creator_id"].To)
	assert.Equal(t, agent.Id, created.Changes["created_via"].To)

	// Naming oneself is no delegation.
	own, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "mine", CreatorID: f.alice.Id})
	require.NoError(t, err)
	assert.Equal(t, f.alice.Id, own.CreatorID)
	assert.Empty(t, own.CreatedVia)

	// The batch create takes it as well.
	batch, err := f.svc.Batch(agent.Id, f.town.Id, []Operation{{Op: opCreate, Message: ptr("batched"), CreatorID: f.bob.Id}})
	require.NoError(t, err)
	assert.Equal(t, f.bob.Id, batch.Todos[0].CreatorID)
	assert.Equal(t, agent.Id, batch.Todos[0].CreatedVia)
}

func TestOnlyBotsCreateForOthers(t *testing.T) {
	f := newFixture(t)
	agent := f.addAgent(t)

	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "as bob", CreatorID: f.bob.Id})
	assert.Equal(t, http.StatusForbidden, statusOf(t, err), "a person cannot put a todo in someone else's name")

	_, err = f.svc.Create(agent.Id, f.town.Id, CreateRequest{Message: "for carol", CreatorID: f.carol.Id})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err), "carol is not a member of town")

	_, err = f.svc.Create(agent.Id, f.town.Id, CreateRequest{Message: "for nobody", CreatorID: model.NewId()})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))

	_, err = f.svc.Create(agent.Id, f.town.Id, CreateRequest{Message: "bad id", CreatorID: "x"})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))

	f.bob.DeleteAt = 1
	_, err = f.svc.Create(agent.Id, f.town.Id, CreateRequest{Message: "for a deactivated user", CreatorID: f.bob.Id})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))

	list, err := f.svc.List(f.alice.Id, f.town.Id, true)
	require.NoError(t, err)
	assert.Empty(t, list.Todos, "nothing was created")
}

func TestComments(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "todo"})
	require.NoError(t, err)

	first, err := f.svc.AddComment(f.bob.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "  first  "})
	require.NoError(t, err)
	assert.Equal(t, "first", first.Message)
	assert.Equal(t, f.bob.Id, first.UserID)
	assert.True(t, first.CanDelete)
	_, err = f.svc.AddComment(f.alice.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "second"})
	require.NoError(t, err)

	// The count is in the list; the todo's revision did not change.
	stored := f.stored(t, todo.ID)
	assert.Equal(t, 2, stored.CommentCount)
	assert.Equal(t, todo.Revision, stored.Revision)
	assert.Equal(t, todo.UpdateAt, stored.UpdateAt)

	// Newest first, with paging and permissions per reader.
	got, err := f.svc.Comments(f.alice.Id, f.town.Id, todo.ID, page{limit: -1})
	require.NoError(t, err)
	require.Len(t, got.Comments, 2)
	assert.Equal(t, 2, got.Total)
	assert.Equal(t, "second", got.Comments[0].Message)
	assert.True(t, got.Comments[0].CanDelete)
	assert.False(t, got.Comments[1].CanDelete, "bob's comment, and alice is no channel admin")
	got, err = f.svc.Comments(f.alice.Id, f.town.Id, todo.ID, page{offset: 1, limit: 5})
	require.NoError(t, err)
	require.Len(t, got.Comments, 1)
	assert.Equal(t, "first", got.Comments[0].Message)

	// Only the author (or an admin) deletes.
	err = f.svc.DeleteComment(f.alice.Id, f.town.Id, todo.ID, first.ID)
	assert.Equal(t, http.StatusForbidden, statusOf(t, err))
	require.NoError(t, f.svc.DeleteComment(f.bob.Id, f.town.Id, todo.ID, first.ID))
	assert.Equal(t, 1, f.stored(t, todo.ID).CommentCount)
	err = f.svc.DeleteComment(f.bob.Id, f.town.Id, todo.ID, first.ID)
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))

	// Validation and access.
	_, err = f.svc.AddComment(f.alice.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "  "})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))
	_, err = f.svc.AddComment(f.alice.Id, f.town.Id, todo.ID, AddCommentRequest{Message: strings.Repeat("x", MaxCommentLength+1)})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))
	_, err = f.svc.AddComment(f.carol.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "hi"})
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
	_, err = f.svc.Comments(f.carol.Id, f.town.Id, todo.ID, page{limit: -1})
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
	_, err = f.svc.AddComment(f.alice.Id, f.town.Id, model.NewId(), AddCommentRequest{Message: "hi"})
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))

	// A comment tells the channel, so open panels refresh the count.
	events := f.api.eventsNamed(WSEventTodosChanged)
	last := events[len(events)-1]
	assert.Equal(t, todo.ID, last.Payload["todo_ids"])
}

func TestBotCommentsForSomeone(t *testing.T) {
	f := newFixture(t)
	agent := f.addAgent(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "todo"})
	require.NoError(t, err)

	c, err := f.svc.AddComment(agent.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "from bob", AuthorID: f.bob.Id})
	require.NoError(t, err)
	assert.Equal(t, f.bob.Id, c.UserID)
	assert.Equal(t, agent.Id, c.CreatedVia)
	assert.True(t, c.CanDelete, "the bot that wrote it may delete it")

	_, err = f.svc.AddComment(f.alice.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "as bob", AuthorID: f.bob.Id})
	assert.Equal(t, http.StatusForbidden, statusOf(t, err))

	got, err := f.svc.Comments(f.bob.Id, f.town.Id, todo.ID, page{limit: -1})
	require.NoError(t, err)
	assert.True(t, got.Comments[0].CanDelete, "bob, its author, may delete it")
}

func TestCommentsGoWithTheirTodo(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "todo"})
	require.NoError(t, err)
	_, err = f.svc.AddComment(f.alice.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "note"})
	require.NoError(t, err)
	require.NotNil(t, f.api.kv[commentKey(todo.ID)])

	require.NoError(t, f.svc.Delete(f.alice.Id, f.town.Id, todo.ID))
	assert.Nil(t, f.api.kv[commentKey(todo.ID)])

	// A comment that arrives for a deleted todo is not kept.
	other, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "other"})
	require.NoError(t, err)
	// The todo is deleted after the comment request found it, before the comment is stored:
	// the deletion has nothing to remove yet.
	var hook func(key string)
	hook = func(key string) {
		if key != commentKey(other.ID) {
			f.api.beforeCAS = hook
			return
		}
		require.NoError(t, f.svc.Delete(f.alice.Id, f.town.Id, other.ID))
	}
	f.api.beforeCAS = hook
	_, err = f.svc.AddComment(f.alice.Id, f.town.Id, other.ID, AddCommentRequest{Message: "late"})
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
	assert.Nil(t, f.api.kv[commentKey(other.ID)])
}

func TestCommentCountIsRepairedOnRead(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "todo"})
	require.NoError(t, err)
	// A comment stored without its count (the count update failed).
	require.NoError(t, f.store.AppendComment(f.town.Id, &Comment{ID: model.NewId(), TodoID: todo.ID, UserID: f.alice.Id, Message: "orphan", CreateAt: 1}))
	assert.Equal(t, 0, f.stored(t, todo.ID).CommentCount)

	got, err := f.svc.Comments(f.alice.Id, f.town.Id, todo.ID, page{limit: -1})
	require.NoError(t, err)
	assert.Equal(t, 1, got.Total)
	assert.Equal(t, 1, f.stored(t, todo.ID).CommentCount)
}

func TestTooManyComments(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "todo"})
	require.NoError(t, err)
	for i := 0; i < MaxCommentsPerTodo; i++ {
		require.NoError(t, f.store.AppendComment(f.town.Id, &Comment{ID: model.NewId(), TodoID: todo.ID, UserID: f.alice.Id, Message: "x"}))
	}
	_, err = f.svc.AddComment(f.alice.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "one more"})
	assert.Equal(t, codeTooManyComments, apiErr(t, err).Code)
}

func TestListPages(t *testing.T) {
	f := newFixture(t)
	// Created oldest first: root1 (with an active and a done subtask), root2, root3; done1.
	ops := []Operation{
		{Op: opCreate, Ref: "r1", Message: ptr("root1")},
		{Op: opCreate, ParentRef: "r1", Message: ptr("child1")},
		{Op: opCreate, ParentRef: "r1", Message: ptr("child-done"), Status: StatusDone},
		{Op: opCreate, Message: ptr("root2")},
		{Op: opCreate, Message: ptr("root3")},
		{Op: opCreate, Message: ptr("done1"), Status: StatusDone},
	}
	_, err := f.svc.Batch(f.alice.Id, f.town.Id, ops)
	require.NoError(t, err)

	messages := func(resp *ListResponse) []string {
		var out []string
		for _, todo := range resp.Todos {
			out = append(out, todo.Message)
		}
		return out
	}

	resp, err := f.svc.ListView(f.alice.Id, f.town.Id, ListQuery{Status: viewActive, Page: page{limit: 2}})
	require.NoError(t, err)
	assert.Equal(t, []string{"root3", "root2"}, messages(resp))
	assert.Equal(t, 3, *resp.Total)
	assert.Equal(t, 4, resp.OpenCount)
	assert.Equal(t, 2, resp.DoneCount)

	// A page never cuts a tree: root1 comes with its active subtask.
	resp, err = f.svc.ListView(f.alice.Id, f.town.Id, ListQuery{Status: viewActive, Page: page{offset: 2, limit: 2}})
	require.NoError(t, err)
	assert.Equal(t, []string{"root1", "child1"}, messages(resp))
	assert.Equal(t, "root1", resp.Todos[1].ParentMessage)

	resp, err = f.svc.ListView(f.alice.Id, f.town.Id, ListQuery{Status: viewClosed, Page: page{limit: 20}})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"child-done", "done1"}, messages(resp))
	assert.Equal(t, 2, *resp.Total)

	resp, err = f.svc.ListView(f.alice.Id, f.town.Id, ListQuery{Status: viewActive, Page: page{offset: 10, limit: 5}})
	require.NoError(t, err)
	assert.Empty(t, resp.Todos)
	assert.Equal(t, 3, *resp.Total)

	_, err = f.svc.ListView(f.alice.Id, f.town.Id, ListQuery{Status: "everything", Page: page{limit: -1}})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))

	// The legacy list is unchanged: everything, no total.
	resp, err = f.svc.List(f.alice.Id, f.town.Id, true)
	require.NoError(t, err)
	assert.Len(t, resp.Todos, 6)
	assert.Nil(t, resp.Total)
}

func TestActivePageUnderAClosedParent(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Batch(f.alice.Id, f.town.Id, []Operation{
		{Op: opCreate, Ref: "p", Message: ptr("closed parent"), Status: StatusDone},
		{Op: opCreate, ParentRef: "p", Message: ptr("open child")},
	})
	require.NoError(t, err)
	resp, err := f.svc.ListView(f.alice.Id, f.town.Id, ListQuery{Status: viewActive, Page: page{limit: 20}})
	require.NoError(t, err)
	require.Len(t, resp.Todos, 1)
	assert.Equal(t, "open child", resp.Todos[0].Message, "an active todo under a closed parent is a unit of its own")
	assert.Equal(t, "closed parent", resp.Todos[0].ParentMessage)
	assert.Equal(t, 1, *resp.Total)
}

func TestHTTPCommentsAndPages(t *testing.T) {
	f := newFixture(t)
	router := newRouter(f.api, f.svc, f.store, f.svc.notifier)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Mattermost-User-ID", f.alice.Id)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	base := "/channels/" + f.town.Id
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "todo", AssigneeID: f.alice.Id})
	require.NoError(t, err)

	rec := do(http.MethodPost, base+"/todos/"+todo.ID+"/comments", `{"message":"hello"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var comment CommentView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &comment))
	assert.Equal(t, "hello", comment.Message)
	assert.Equal(t, http.StatusBadRequest, do(http.MethodPost, base+"/todos/"+todo.ID+"/comments", `{"message":"x","text":"y"}`).Code)

	rec = do(http.MethodGet, base+"/todos/"+todo.ID+"/comments?limit=10", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var comments CommentPage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &comments))
	assert.Equal(t, 1, comments.Total)

	rec = do(http.MethodGet, base+"/todos?status=active&limit=20", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"total":1`)
	assert.Contains(t, rec.Body.String(), `"comment_count":1`)

	assert.Equal(t, http.StatusBadRequest, do(http.MethodGet, base+"/todos?status=active&limit=0", "").Code)
	assert.Equal(t, http.StatusBadRequest, do(http.MethodGet, base+"/todos?status=active&limit=1001", "").Code)
	assert.Equal(t, http.StatusBadRequest, do(http.MethodGet, base+"/todos?status=closed&offset=-1", "").Code)
	assert.Equal(t, http.StatusBadRequest, do(http.MethodGet, base+"/todos?limit=5", "").Code, "a page needs a view")

	rec = do(http.MethodGet, "/assigned?limit=1", "")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"total":1`)

	rec = do(http.MethodDelete, base+"/todos/"+todo.ID+"/comments/"+comment.ID, "")
	assert.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	assert.Equal(t, 0, f.stored(t, todo.ID).CommentCount)
}

func TestStoredCommentIsASuccessEvenIfItsCountFails(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "todo"})
	require.NoError(t, err)
	// Every attempt of the count update loses its race: the comment is stored, the count not.
	var hook func(key string)
	hook = func(key string) {
		if key != channelKey(f.town.Id) {
			f.api.beforeCAS = hook
			return
		}
		f.api.casFailures = storeRetries
	}
	f.api.beforeCAS = hook
	events := len(f.api.eventsNamed(WSEventTodosChanged))

	c, err := f.svc.AddComment(f.alice.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "kept"})
	require.NoError(t, err, "a stored comment is never reported as failed: a retry would store it twice")
	assert.Equal(t, "kept", c.Message)
	assert.Equal(t, 0, f.stored(t, todo.ID).CommentCount)
	assert.Len(t, f.api.eventsNamed(WSEventTodosChanged), events+1, "the channel still hears of it")

	// The next read repairs the count and tells the channel.
	got, err := f.svc.Comments(f.bob.Id, f.town.Id, todo.ID, page{limit: -1})
	require.NoError(t, err)
	assert.Equal(t, 1, got.Total)
	assert.Equal(t, 1, f.stored(t, todo.ID).CommentCount)
	assert.Len(t, f.api.eventsNamed(WSEventTodosChanged), events+2)
}

func TestCommentEventsKeepTheTodoRevision(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "todo", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	assigned := len(f.api.eventsNamed(WSEventAssignedChanged))

	_, err = f.svc.AddComment(f.alice.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "note"})
	require.NoError(t, err)
	events := f.api.eventsNamed(WSEventTodosChanged)
	last := events[len(events)-1]
	assert.Equal(t, todo.ID, last.Payload["todo_ids"])
	assert.JSONEq(t, `{"`+todo.ID+`":1}`, last.Payload["revisions"].(string))
	byUser := f.api.eventsNamed(WSEventAssignedChanged)[assigned:]
	require.Len(t, byUser, 1)
	assert.Equal(t, f.bob.Id, byUser[0].Broadcast.UserId)
}

func TestPrunedTodosTakeTheirComments(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxDoneTodosPerChannel = json.RawMessage(`1`)
	old, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "old"})
	require.NoError(t, err)
	_, err = f.svc.AddComment(f.alice.Id, f.town.Id, old.ID, AddCommentRequest{Message: "note"})
	require.NoError(t, err)
	_, err = f.svc.Complete(f.alice.Id, f.town.Id, old.ID)
	require.NoError(t, err)
	newer, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "newer"})
	require.NoError(t, err)
	_, err = f.svc.Complete(f.alice.Id, f.town.Id, newer.ID)
	require.NoError(t, err)

	list, err := f.svc.List(f.alice.Id, f.town.Id, true)
	require.NoError(t, err)
	require.Len(t, list.Todos, 1, "the oldest closed todo was pruned")
	assert.Nil(t, f.api.kv[commentKey(old.ID)])
}

func TestBotDeletesWhatItCreatedForSomeone(t *testing.T) {
	f := newFixture(t)
	agent := f.addAgent(t)
	todo, err := f.svc.Create(agent.Id, f.town.Id, CreateRequest{Message: "for alice", CreatorID: f.alice.Id})
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, statusOf(t, f.svc.Delete(f.bob.Id, f.town.Id, todo.ID)))
	require.NoError(t, f.svc.Delete(agent.Id, f.town.Id, todo.ID))
}

func TestActingForSomeoneNeedsTheirWriteAccess(t *testing.T) {
	f := newFixture(t)
	agent := f.addAgent(t)
	f.api.denied[permKey(f.bob.Id, f.town.Id, model.PermissionCreatePost)] = true

	_, err := f.svc.Create(agent.Id, f.town.Id, CreateRequest{Message: "for bob", CreatorID: f.bob.Id})
	assert.Equal(t, http.StatusForbidden, statusOf(t, err), "bob could not have written it")
	todo, err := f.svc.Create(agent.Id, f.town.Id, CreateRequest{Message: "own"})
	require.NoError(t, err)
	_, err = f.svc.AddComment(agent.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "as bob", AuthorID: f.bob.Id})
	assert.Equal(t, http.StatusForbidden, statusOf(t, err))
	_, err = f.svc.AddComment(agent.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "as carol", AuthorID: f.carol.Id})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err), "carol is not a member")

	// A person naming someone else is refused as such, whatever the id looks like.
	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", CreatorID: "not-an-id"})
	assert.Equal(t, http.StatusForbidden, statusOf(t, err))
}

func TestAdminsAndDMMembersDeleteAnyComment(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "todo"})
	require.NoError(t, err)
	c, err := f.svc.AddComment(f.alice.Id, f.town.Id, todo.ID, AddCommentRequest{Message: "alice's"})
	require.NoError(t, err)
	f.api.granted[permKey(f.bob.Id, f.town.Id, model.PermissionManageChannelRoles)] = true
	require.NoError(t, f.svc.DeleteComment(f.bob.Id, f.town.Id, todo.ID, c.ID))

	dmTodo, err := f.svc.Create(f.alice.Id, f.dm.Id, CreateRequest{Message: "dm todo"})
	require.NoError(t, err)
	c, err = f.svc.AddComment(f.alice.Id, f.dm.Id, dmTodo.ID, AddCommentRequest{Message: "alice's"})
	require.NoError(t, err)
	require.NoError(t, f.svc.DeleteComment(f.bob.Id, f.dm.Id, dmTodo.ID, c.ID))

	// An unknown comment is a 404 and writes nothing.
	before := f.api.kv[commentKey(todo.ID)]
	err = f.svc.DeleteComment(f.bob.Id, f.town.Id, todo.ID, model.NewId())
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
	assert.Equal(t, before, f.api.kv[commentKey(todo.ID)])
}

func TestClosedPageIsMostRecentlyClosedFirst(t *testing.T) {
	f := newFixture(t)
	var ids []string
	for _, m := range []string{"a", "b", "c"} {
		todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: m})
		require.NoError(t, err)
		ids = append(ids, todo.ID)
	}
	// Closed in the order b, a, c.
	for _, i := range []int{1, 0, 2} {
		_, err := f.svc.Complete(f.alice.Id, f.town.Id, ids[i])
		require.NoError(t, err)
	}
	resp, err := f.svc.ListView(f.alice.Id, f.town.Id, ListQuery{Status: viewClosed, Page: page{offset: 1, limit: 2}})
	require.NoError(t, err)
	require.Len(t, resp.Todos, 2)
	assert.Equal(t, "a", resp.Todos[0].Message)
	assert.Equal(t, "b", resp.Todos[1].Message)
	assert.Equal(t, 3, *resp.Total)
}
