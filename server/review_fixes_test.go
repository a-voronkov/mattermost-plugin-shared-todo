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

// Tests for the classes of defects found in review: each one pins the fixed behaviour.

func TestNoDMToRecipientWhoLeftTheChannel(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.bob.Id, f.town.Id, CreateRequest{Message: "secret plan"})
	require.NoError(t, err)

	delete(f.api.members[f.town.Id], f.bob.Id)
	_, err = f.svc.Complete(f.alice.Id, f.town.Id, todo.ID)
	require.NoError(t, err)
	assert.Empty(t, f.api.dmsTo(f.bob.Id), "a creator who left must not learn about the channel by DM")
}

func TestBotPostsDoNotMentionAnyone(t *testing.T) {
	f := newFixture(t)
	post := f.api.addPost(f.town, f.bob, "please")
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{
		Message: "tell @channel and @carol", AssigneeID: f.bob.Id, PostID: post.Id, ReplyToThread: true,
	})
	require.NoError(t, err)

	dms := f.api.dmsTo(f.bob.Id)
	require.Len(t, dms, 1)
	reply := f.api.created[len(f.api.created)-1]
	require.Equal(t, post.Id, reply.RootId)
	for _, p := range []*model.Post{dms[0], reply} {
		assert.NotContains(t, p.Message, "@channel")
		assert.NotContains(t, p.Message, "@carol")
		assert.Contains(t, p.Message, "@"+zeroWidthSpace+"channel")
	}
}

func TestThreadReplySkipsThreadMovedToAnotherChannel(t *testing.T) {
	f := newFixture(t)
	post := f.api.addPost(f.town, f.bob, "please")
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", PostID: post.Id, ReplyToThread: true})
	require.NoError(t, err)
	repliesBefore := len(f.api.created)

	other := f.api.addChannel(f.team, model.ChannelTypeOpen, "other", f.alice)
	post.ChannelId = other.Id
	_, err = f.svc.Complete(f.alice.Id, f.town.Id, todo.ID)
	require.NoError(t, err)
	assert.Len(t, f.api.created, repliesBefore, "no reply in the thread's new channel")
}

func TestSyncAssignmentsRepairsTheIndex(t *testing.T) {
	f := newFixture(t)
	open, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "open", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	done, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "done", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	_, err = f.svc.Complete(f.alice.Id, f.town.Id, done.ID)
	require.NoError(t, err)

	// Corrupt the index: lose the open todo, keep the done one twice, add a deleted one.
	stale := []AssignmentRef{
		{ChannelID: f.town.Id, TodoID: done.ID},
		{ChannelID: f.town.Id, TodoID: done.ID},
		{ChannelID: f.town.Id, TodoID: model.NewId()},
		{ChannelID: f.dm.Id, TodoID: open.ID}, // same id, other channel: not ours to touch
	}
	raw, _ := json.Marshal(&assignmentIndex{Rev: 7, Refs: stale})
	f.api.kv[assignedKey(f.bob.Id)] = raw

	require.NoError(t, f.store.SyncAssignments(f.bob.Id, f.town.Id, open.ID, done.ID, stale[2].TodoID))
	refs, err := f.store.GetAssignments(f.bob.Id)
	require.NoError(t, err)
	assert.Equal(t, []AssignmentRef{{ChannelID: f.town.Id, TodoID: open.ID}, stale[3]}, refs)

	// Already in sync: the content stays, the revision still moves on.
	require.NoError(t, f.store.SyncAssignments(f.bob.Id, f.town.Id, open.ID))
	index, _, err := f.store.getAssignmentIndex(f.bob.Id)
	require.NoError(t, err)
	assert.Equal(t, int64(9), index.Rev)
	assert.Equal(t, refs, index.Refs)
}

// The interleaving from review: the completion's sync reads the index and the completed state,
// then the todo is reopened and the reopen's sync finds the index already right. Without a
// revision the completion's compare-and-set would still match and drop the reopened todo.
func TestStaleSyncCannotDropAReopenedTodo(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	_, err = f.store.UpdateChannelTodos(f.town.Id, func(list *ChannelTodos) error {
		list.Todos[0].setStatus(StatusDone, "", f.clock, f.alice.Id, false)
		return nil
	})
	require.NoError(t, err)

	f.api.beforeCAS = func(key string) {
		require.Equal(t, assignedKey(f.bob.Id), key)
		_, rerr := f.store.UpdateChannelTodos(f.town.Id, func(list *ChannelTodos) error {
			list.Todos[0].setStatus(StatusOpen, "", f.clock, f.alice.Id, false)
			return nil
		})
		require.NoError(t, rerr)
		require.NoError(t, f.store.SyncAssignments(f.bob.Id, f.town.Id, todo.ID))
	}
	require.NoError(t, f.store.SyncAssignments(f.bob.Id, f.town.Id, todo.ID))

	refs, err := f.store.GetAssignments(f.bob.Id)
	require.NoError(t, err)
	assert.Equal(t, []AssignmentRef{{ChannelID: f.town.Id, TodoID: todo.ID}}, refs)
}

func TestParentAssigneeHearsAboutSubtaskProgress(t *testing.T) {
	f := newFixture(t)
	parent, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "parent", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	sub, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "sub", ParentID: parent.ID})
	require.NoError(t, err)
	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "other", ParentID: parent.ID})
	require.NoError(t, err)

	toBob := func() int {
		n := 0
		for _, e := range f.api.eventsNamed(WSEventAssignedChanged) {
			if e.Broadcast.UserId == f.bob.Id {
				n++
			}
		}
		return n
	}
	before := toBob()
	_, err = f.svc.Complete(f.alice.Id, f.town.Id, sub.ID)
	require.NoError(t, err)
	assert.Equal(t, before+1, toBob(), "the parent stays open, but its progress in bob's list changed")

	// Moving the subtask away changes the old parent's progress too.
	before = toBob()
	_, err = f.svc.SetParent(f.alice.Id, f.town.Id, sub.ID, "")
	require.NoError(t, err)
	assert.Equal(t, before+1, toBob())
}

func TestDeletingAParentNotifiesTheAssigneesOfItsSubtasks(t *testing.T) {
	f := newFixture(t)
	parent, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "parent"})
	require.NoError(t, err)
	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "sub", ParentID: parent.ID, AssigneeID: f.bob.Id})
	require.NoError(t, err)

	before := 0
	for _, e := range f.api.eventsNamed(WSEventAssignedChanged) {
		if e.Broadcast.UserId == f.bob.Id {
			before++
		}
	}
	require.NoError(t, f.svc.Delete(f.alice.Id, f.town.Id, parent.ID))
	after := 0
	for _, e := range f.api.eventsNamed(WSEventAssignedChanged) {
		if e.Broadcast.UserId == f.bob.Id {
			after++
		}
	}
	assert.Equal(t, before+1, after, "bob's subtask moved to the top level")
}

func TestAssignedCarriesWritePermission(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", AssigneeID: f.bob.Id})
	require.NoError(t, err)

	todos, err := f.svc.Assigned(f.bob.Id)
	require.NoError(t, err)
	require.Len(t, todos, 1)
	assert.True(t, todos[0].CanWrite)

	f.town.DeleteAt = 1 // archived
	todos, err = f.svc.Assigned(f.bob.Id)
	require.NoError(t, err)
	require.Len(t, todos, 1)
	assert.False(t, todos[0].CanWrite)
}

func TestPruneNeverRemovesTheRequestedTodo(t *testing.T) {
	f := newFixture(t)
	var ids []string
	for _, m := range []string{"a", "b", "c"} {
		td, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: m})
		require.NoError(t, err)
		_, err = f.svc.Complete(f.alice.Id, f.town.Id, td.ID)
		require.NoError(t, err)
		ids = append(ids, td.ID)
	}

	f.cfg.MaxDoneTodosPerChannel = json.RawMessage(`1`)
	desc := "edited"
	view, err := f.svc.Update(f.alice.Id, f.town.Id, ids[0], UpdateRequest{Description: &desc})
	require.NoError(t, err, "the oldest completed todo is edited, not pruned away under the request")
	assert.Equal(t, "edited", view.Description)

	list, err := f.store.GetChannelTodos(f.town.Id)
	require.NoError(t, err)
	kept, _ := list.Find(ids[0])
	assert.NotNil(t, kept)
}

func TestEmptyPatchChangesNothing(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x"})
	require.NoError(t, err)
	events := len(f.api.events)

	view, err := f.svc.Update(f.alice.Id, f.town.Id, todo.ID, UpdateRequest{})
	require.NoError(t, err)
	assert.Equal(t, todo.UpdateAt, view.UpdateAt)
	assert.Len(t, f.api.events, events, "a no-op publishes no events")
}

func TestMembersHonourFullNamePrivacy(t *testing.T) {
	f := newFixture(t)
	f.bob.FirstName, f.bob.LastName, f.bob.Nickname = "Robert", "Smith", "bobby"

	find := func() *Member {
		members, err := f.svc.Members(f.alice.Id, f.town.Id, "bo")
		require.NoError(t, err)
		require.Len(t, members, 1)
		return members[0]
	}
	assert.Equal(t, "Robert", find().FirstName)

	f.api.hideFullNames = true
	m := find()
	assert.Empty(t, m.FirstName)
	assert.Empty(t, m.LastName)
	assert.Equal(t, "bobby", m.Nickname)
}

func TestHTTPRequiresAssigneeAndParentFields(t *testing.T) {
	f := newFixture(t)
	router := newRouter(f.api, f.svc, f.store, f.svc.notifier)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	base := "/api/v1/channels/" + f.town.Id + "/todos/" + todo.ID

	for _, path := range []string{base + "/assign", base + "/parent"} {
		for _, body := range []string{``, `{}`, `{"assignee":"x"}`} {
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			req.Header.Set("Mattermost-User-ID", f.alice.Id)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusBadRequest, rec.Code, "%s %q", path, body)
		}
	}

	list, err := f.store.GetChannelTodos(f.town.Id)
	require.NoError(t, err)
	stored, _ := list.Find(todo.ID)
	assert.Equal(t, f.bob.Id, stored.AssigneeID, "a malformed request must not unassign")
}

func TestListingsAreBounded(t *testing.T) {
	lines := make([]string, maxListLines+10)
	for i := range lines {
		lines[i] = "x"
	}
	text := bulletList("en", lines)
	assert.Equal(t, maxListLines, strings.Count(text, "* "))
	assert.True(t, strings.HasSuffix(text, "…and 10 more."), text)

	long := strings.Repeat("я", maxLineRunes+5) + "\nsecond line"
	short := shortLine(long)
	assert.Equal(t, maxLineRunes+1, len([]rune(short)))
	assert.True(t, strings.HasSuffix(short, "…"))
}

func TestReminderIsClaimedOnce(t *testing.T) {
	f := newFixture(t)
	due := func(last int64) bool { return last == 0 }

	ok, err := f.store.ClaimReminder(f.bob.Id, 1000, due)
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = f.store.ClaimReminder(f.bob.Id, 2000, due)
	require.NoError(t, err)
	assert.False(t, ok, "not due any more")

	// A concurrent claim that lost the compare-and-set does not send.
	f.api.casFailures = 1
	ok, err = f.store.ClaimReminder(f.alice.Id, 1000, due)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestChannelListSizeIsCapped(t *testing.T) {
	f := newFixture(t)
	huge := strings.Repeat("x", maxChannelListBytes)

	_, err := f.store.UpdateChannelTodos(f.town.Id, func(list *ChannelTodos) error {
		list.Todos = append(list.Todos, &Todo{ID: model.NewId(), Description: huge})
		return nil
	})
	assert.Equal(t, http.StatusConflict, statusOf(t, err))

	// A list that is already too large may still shrink.
	raw, _ := json.Marshal(&ChannelTodos{Todos: []*Todo{{ID: model.NewId(), Description: huge}, {ID: model.NewId(), Description: huge}}})
	f.api.kv[channelKey(f.town.Id)] = raw
	_, err = f.store.UpdateChannelTodos(f.town.Id, func(list *ChannelTodos) error {
		list.Todos = list.Todos[:1]
		return nil
	})
	assert.NoError(t, err)
}
