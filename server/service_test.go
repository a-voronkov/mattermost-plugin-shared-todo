package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fixture struct {
	api   *fakeAPI
	store *Store
	svc   *Service
	cfg   *configuration
	bot   *model.User
	team  *model.Team
	alice *model.User
	bob   *model.User
	carol *model.User // not a member of town
	town  *model.Channel
	dm    *model.Channel
	clock int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{api: newFakeAPI(), cfg: &configuration{}, clock: 1_700_000_000_000}
	f.bot = f.api.addUser("shared-todo")
	f.bot.IsBot = true
	f.team = f.api.addTeam("team")
	f.alice = f.api.addUser("alice")
	f.bob = f.api.addUser("bob")
	f.carol = f.api.addUser("carol")
	f.town = f.api.addChannel(f.team, model.ChannelTypeOpen, "town", f.alice, f.bob)
	f.dm = f.api.addChannel(nil, model.ChannelTypeDirect, "", f.alice, f.bob)

	f.store = NewStore(f.api)
	notifier := NewNotifier(f.api, func() string { return f.bot.Id })
	f.svc = NewService(f.api, f.store, notifier, func() *configuration { return f.cfg })
	f.svc.now = func() int64 { f.clock += 1000; return f.clock }
	return f
}

func statusOf(t *testing.T, err error) int {
	t.Helper()
	require.Error(t, err)
	ae, ok := asAPIError(err)
	require.True(t, ok, "expected an apiError, got %v", err)
	return ae.Status
}

func TestCreateAndList(t *testing.T) {
	f := newFixture(t)

	first, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "  first  "})
	require.NoError(t, err)
	assert.Equal(t, "first", first.Message)
	assert.Equal(t, StatusOpen, first.Status)
	assert.Equal(t, f.alice.Id, first.CreatorID)
	assert.True(t, first.CanDelete)

	_, err = f.svc.Create(f.bob.Id, f.town.Id, CreateRequest{Message: "second", AssigneeID: f.alice.Id})
	require.NoError(t, err)

	// Every member sees the same list, newest first.
	for _, user := range []*model.User{f.alice, f.bob} {
		resp, lerr := f.svc.List(user.Id, f.town.Id, false)
		require.NoError(t, lerr)
		require.Len(t, resp.Todos, 2)
		assert.Equal(t, "second", resp.Todos[0].Message)
		assert.Equal(t, "first", resp.Todos[1].Message)
		assert.Equal(t, 2, resp.OpenCount)
		assert.True(t, resp.CanWrite)
	}

	// Bob created "second" and alice "first": each may delete only their own (not moderators).
	resp, _ := f.svc.List(f.bob.Id, f.town.Id, false)
	assert.True(t, resp.Todos[0].CanDelete)
	assert.False(t, resp.Todos[1].CanDelete)

	assert.Len(t, f.api.eventsNamed(WSEventTodosChanged), 2)
	assert.Equal(t, f.town.Id, f.api.eventsNamed(WSEventTodosChanged)[0].Broadcast.ChannelId)
}

func TestListsAreSeparatePerChannel(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "in town"})
	require.NoError(t, err)
	_, err = f.svc.Create(f.alice.Id, f.dm.Id, CreateRequest{Message: "in dm"})
	require.NoError(t, err)

	town, _ := f.svc.List(f.bob.Id, f.town.Id, false)
	dm, _ := f.svc.List(f.bob.Id, f.dm.Id, false)
	require.Len(t, town.Todos, 1)
	require.Len(t, dm.Todos, 1)
	assert.Equal(t, "in town", town.Todos[0].Message)
	assert.Equal(t, "in dm", dm.Todos[0].Message)
}

func TestNonMemberCannotReadOrWrite(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.List(f.carol.Id, f.town.Id, false)
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))

	_, err = f.svc.Create(f.carol.Id, f.town.Id, CreateRequest{Message: "x"})
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))

	_, err = f.svc.List(f.alice.Id, model.NewId(), false)
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
}

func TestReadOnlyMemberCannotWrite(t *testing.T) {
	f := newFixture(t)
	f.api.denied[permKey(f.bob.Id, f.town.Id, model.PermissionCreatePost)] = true

	resp, err := f.svc.List(f.bob.Id, f.town.Id, false)
	require.NoError(t, err)
	assert.False(t, resp.CanWrite)

	_, err = f.svc.Create(f.bob.Id, f.town.Id, CreateRequest{Message: "x"})
	assert.Equal(t, http.StatusForbidden, statusOf(t, err))
}

func TestArchivedChannelIsReadOnly(t *testing.T) {
	f := newFixture(t)
	f.town.DeleteAt = 1
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x"})
	assert.Equal(t, http.StatusForbidden, statusOf(t, err))
}

func TestCreateValidation(t *testing.T) {
	f := newFixture(t)

	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "   "})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))

	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: strings.Repeat("я", MaxMessageLength+1)})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))

	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: strings.Repeat("я", MaxMessageLength)})
	assert.NoError(t, err)

	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", AssigneeID: f.carol.Id})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err), "assignee must be a channel member")

	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", AssigneeID: f.bot.Id})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err), "the plugin's own bot cannot be assigned")

	otherChannel := f.api.addChannel(f.team, model.ChannelTypeOpen, "other", f.alice)
	foreignPost := f.api.addPost(otherChannel, f.alice, "hello")
	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", PostID: foreignPost.Id})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err), "post must be in the same channel")
}

func TestCreateFromPostRepliesInThread(t *testing.T) {
	f := newFixture(t)
	post := f.api.addPost(f.town, f.bob, "please do it")

	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "do it", PostID: post.Id, ReplyToThread: true})
	require.NoError(t, err)
	assert.Equal(t, "https://mm.example.com/_redirect/pl/"+post.Id, todo.PostPermalink)

	require.Len(t, f.api.created, 1)
	reply := f.api.created[0]
	assert.Equal(t, post.Id, reply.RootId)
	assert.Equal(t, f.bot.Id, reply.UserId)
	assert.Contains(t, reply.Message, "@"+zeroWidthSpace+"alice added a todo", "the actor is not mentioned about their own action")
}

func TestAssignNotifiesAndIndexes(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "review"})
	require.NoError(t, err)

	_, err = f.svc.Assign(f.alice.Id, f.town.Id, todo.ID, f.carol.Id)
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))

	assigned, err := f.svc.Assign(f.alice.Id, f.town.Id, todo.ID, f.bob.Id)
	require.NoError(t, err)
	assert.Equal(t, f.bob.Id, assigned.AssigneeID)

	dms := f.api.dmsTo(f.bob.Id)
	require.Len(t, dms, 1)
	assert.Contains(t, dms[0].Message, "@alice assigned you a todo in [~town](https://mm.example.com/team/channels/town)")
	assert.Contains(t, dms[0].Message, "> review")

	mine, err := f.svc.Assigned(f.bob.Id)
	require.NoError(t, err)
	require.Len(t, mine, 1)
	assert.Equal(t, todo.ID, mine[0].ID)
	assert.Equal(t, "TOWN", mine[0].ChannelDisplayName)
	assert.Equal(t, "team", mine[0].TeamName)

	// Reassign to alice: bob is told and loses it; alice assigned it to herself, so no DM to her.
	_, err = f.svc.Assign(f.alice.Id, f.town.Id, todo.ID, f.alice.Id)
	require.NoError(t, err)
	dms = f.api.dmsTo(f.bob.Id)
	require.Len(t, dms, 2)
	assert.Contains(t, dms[1].Message, "took a todo off you")
	mine, _ = f.svc.Assigned(f.bob.Id)
	assert.Empty(t, mine)
	mine, _ = f.svc.Assigned(f.alice.Id)
	assert.Len(t, mine, 1)

	// Unassign.
	_, err = f.svc.Assign(f.alice.Id, f.town.Id, todo.ID, "")
	require.NoError(t, err)
	mine, _ = f.svc.Assigned(f.alice.Id)
	assert.Empty(t, mine)
	resp, _ := f.svc.List(f.alice.Id, f.town.Id, false)
	assert.Equal(t, "", resp.Todos[0].AssigneeID)
}

func TestNotifyAssigneeSetting(t *testing.T) {
	f := newFixture(t)
	f.cfg.NotifyAssignee = model.NewPointer(false)
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "quiet", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	assert.Empty(t, f.api.dmsTo(f.bob.Id))
}

func TestCompleteAndReopen(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "ship", AssigneeID: f.bob.Id})
	require.NoError(t, err)

	done, err := f.svc.Complete(f.bob.Id, f.town.Id, todo.ID)
	require.NoError(t, err)
	assert.Equal(t, StatusDone, done.Status)
	assert.Equal(t, f.bob.Id, done.CompletedBy)
	assert.NotZero(t, done.CompletedAt)

	// The creator is told that someone else completed it.
	dms := f.api.dmsTo(f.alice.Id)
	require.Len(t, dms, 1)
	assert.Contains(t, dms[0].Message, "@bob completed a todo you created")

	// Done todos are hidden unless asked for, but counted.
	resp, _ := f.svc.List(f.alice.Id, f.town.Id, false)
	assert.Empty(t, resp.Todos)
	assert.Equal(t, 1, resp.DoneCount)
	resp, _ = f.svc.List(f.alice.Id, f.town.Id, true)
	require.Len(t, resp.Todos, 1)
	assert.Equal(t, StatusDone, resp.Todos[0].Status)

	mine, _ := f.svc.Assigned(f.bob.Id)
	assert.Empty(t, mine, "completed todos leave the assignee's list")

	// Completing again is a no-op.
	eventsBefore := len(f.api.events)
	_, err = f.svc.Complete(f.alice.Id, f.town.Id, todo.ID)
	require.NoError(t, err)
	assert.Equal(t, eventsBefore, len(f.api.events))

	reopened, err := f.svc.Reopen(f.alice.Id, f.town.Id, todo.ID)
	require.NoError(t, err)
	assert.Equal(t, StatusOpen, reopened.Status)
	assert.Zero(t, reopened.CompletedAt)
	assert.Empty(t, reopened.CompletedBy)
	mine, _ = f.svc.Assigned(f.bob.Id)
	assert.Len(t, mine, 1, "reopened todos come back to the assignee")
}

func TestCompletedListOrderAndPruning(t *testing.T) {
	f := newFixture(t)
	f.cfg.MaxDoneTodosPerChannel = json.RawMessage(`"2"`)

	var ids []string
	for _, m := range []string{"a", "b", "c", "d"} {
		todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: m})
		require.NoError(t, err)
		ids = append(ids, todo.ID)
	}
	for _, id := range ids[:3] { // complete a, b, c in that order
		_, err := f.svc.Complete(f.alice.Id, f.town.Id, id)
		require.NoError(t, err)
	}

	resp, err := f.svc.List(f.alice.Id, f.town.Id, true)
	require.NoError(t, err)
	var msgs []string
	for _, td := range resp.Todos {
		msgs = append(msgs, td.Message)
	}
	// Open first, then done by completion time desc; "a" (completed first) was pruned.
	assert.Equal(t, []string{"d", "c", "b"}, msgs)
	assert.Equal(t, 2, resp.DoneCount)
}

func TestDeletePermissions(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "mine", AssigneeID: f.bob.Id})
	require.NoError(t, err)

	err = f.svc.Delete(f.bob.Id, f.town.Id, todo.ID)
	assert.Equal(t, http.StatusForbidden, statusOf(t, err))

	// A channel admin may delete anybody's todo.
	f.api.granted[permKey(f.bob.Id, f.town.Id, model.PermissionManageChannelRoles)] = true
	require.NoError(t, f.svc.Delete(f.bob.Id, f.town.Id, todo.ID))

	resp, _ := f.svc.List(f.alice.Id, f.town.Id, true)
	assert.Empty(t, resp.Todos)
	mine, _ := f.svc.Assigned(f.bob.Id)
	assert.Empty(t, mine)

	err = f.svc.Delete(f.alice.Id, f.town.Id, todo.ID)
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
}

func TestAnyDMMemberMayDelete(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.dm.Id, CreateRequest{Message: "shared"})
	require.NoError(t, err)
	resp, _ := f.svc.List(f.bob.Id, f.dm.Id, false)
	assert.True(t, resp.Todos[0].CanDelete)
	require.NoError(t, f.svc.Delete(f.bob.Id, f.dm.Id, todo.ID))
}

func TestUpdate(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "old", Description: "keep"})
	require.NoError(t, err)

	msg := "new"
	updated, err := f.svc.Update(f.bob.Id, f.town.Id, todo.ID, UpdateRequest{Message: &msg})
	require.NoError(t, err)
	assert.Equal(t, "new", updated.Message)
	assert.Equal(t, "keep", updated.Description)

	empty := ""
	_, err = f.svc.Update(f.bob.Id, f.town.Id, todo.ID, UpdateRequest{Message: &empty})
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))

	_, err = f.svc.Update(f.bob.Id, f.town.Id, model.NewId(), UpdateRequest{Message: &msg})
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
}

func TestStoreRetriesOnContention(t *testing.T) {
	f := newFixture(t)
	f.api.casFailures = storeRetries - 1
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "eventually"})
	require.NoError(t, err)

	f.api.casFailures = storeRetries
	_, err = f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "never"})
	assert.ErrorIs(t, err, errStoreContention)

	resp, _ := f.svc.List(f.alice.Id, f.town.Id, false)
	require.Len(t, resp.Todos, 1)
	assert.Equal(t, "eventually", resp.Todos[0].Message)
}

func TestAssignedDropsStaleRefsAndHiddenChannels(t *testing.T) {
	f := newFixture(t)
	todo, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	// Refs to things that do not exist.
	require.NoError(t, f.store.AddAssignment(f.bob.Id, AssignmentRef{ChannelID: model.NewId(), TodoID: model.NewId()}))
	require.NoError(t, f.store.AddAssignment(f.bob.Id, AssignmentRef{ChannelID: f.town.Id, TodoID: model.NewId()}))

	mine, err := f.svc.Assigned(f.bob.Id)
	require.NoError(t, err)
	require.Len(t, mine, 1)
	assert.Equal(t, todo.ID, mine[0].ID)

	refs, _ := f.store.GetAssignments(f.bob.Id)
	assert.Len(t, refs, 1, "stale refs are removed from the index")

	// Bob leaves the channel: the todo is not shown to him any more.
	delete(f.api.members[f.town.Id], f.bob.Id)
	mine, err = f.svc.Assigned(f.bob.Id)
	require.NoError(t, err)
	assert.Empty(t, mine)
}

func TestAssignedInDMShowsOtherUser(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Create(f.alice.Id, f.dm.Id, CreateRequest{Message: "x", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	mine, err := f.svc.Assigned(f.bob.Id)
	require.NoError(t, err)
	require.Len(t, mine, 1)
	assert.Equal(t, "alice", mine[0].ChannelDisplayName)
	assert.Equal(t, "D", mine[0].ChannelType)
	assert.Empty(t, mine[0].TeamName)

	dms := f.api.dmsTo(f.bob.Id)
	require.NotEmpty(t, dms)
	assert.Contains(t, dms[len(dms)-1].Message, "in your direct messages")
}

func TestMembers(t *testing.T) {
	f := newFixture(t)
	f.api.members[f.town.Id][f.bot.Id] = true

	all, err := f.svc.Members(f.alice.Id, f.town.Id, "")
	require.NoError(t, err)
	var names []string
	for _, m := range all {
		names = append(names, m.Username)
	}
	assert.ElementsMatch(t, []string{"alice", "bob"}, names, "the plugin's own bot is not offered")

	found, err := f.svc.Members(f.alice.Id, f.town.Id, "@bo")
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, "bob", found[0].Username)

	_, err = f.svc.Members(f.carol.Id, f.town.Id, "")
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
}

func TestRussianNotifications(t *testing.T) {
	f := newFixture(t)
	f.bob.Locale = "ru"
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "x", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	dms := f.api.dmsTo(f.bob.Id)
	require.Len(t, dms, 1)
	assert.Contains(t, dms[0].Message, "назначил(а) вам задачу в канале")
}
