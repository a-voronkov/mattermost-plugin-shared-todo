package main

import (
	"encoding/json"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
)

// Notification kinds: the dm.* and thread.* texts of i18n.go.
const (
	noticeAssigned   = "assigned"
	noticeUnassigned = "unassigned"
	noticeCompleted  = "completed"
	noticeCancelled  = "cancelled"
	noticeBlocked    = "blocked"
	noticeCreated    = "created"
	noticeReopened   = "reopened"
	noticeDeleted    = "deleted"
	// noticeRecurring goes to the assignee of a todo a recurring series created.
	noticeRecurring = "recurring"
)

// noticeGroup is one message to send: the todos of one kind for one recipient (a DM) or for
// one thread (a thread reply).
type noticeGroup struct {
	key   string // recipient user id, or the post id of the thread
	kind  string
	todos []*Todo
}

// notices collects the notifications of one request, so that each recipient gets one
// message per kind however many todos the request changed.
type notices struct {
	dms     []*noticeGroup
	threads []*noticeGroup
	index   map[string]*noticeGroup
}

func newNotices() *notices {
	return &notices{index: map[string]*noticeGroup{}}
}

func (n *notices) add(groups *[]*noticeGroup, scope, key, kind string, todo *Todo) {
	id := scope + "\x00" + key + "\x00" + kind
	g := n.index[id]
	if g == nil {
		g = &noticeGroup{key: key, kind: kind}
		n.index[id] = g
		*groups = append(*groups, g)
	}
	g.todos = append(g.todos, todo)
}

// dm queues a direct message of the kind about todo to the user.
func (n *notices) dm(userID, kind string, todo *Todo) {
	if userID != "" {
		n.add(&n.dms, "dm", userID, kind, todo)
	}
}

// thread queues a reply of the kind in the thread the todo was created from, if it asked for one.
func (n *notices) thread(kind string, todo *Todo) {
	if todo.ReplyToThread && todo.PostID != "" {
		n.add(&n.threads, "thread", todo.PostID, kind, todo)
	}
}

// ids collects todo ids per user, in first-seen order.
type ids struct {
	order []string
	byKey map[string][]string
}

func (x *ids) add(key, id string) {
	if key == "" {
		return
	}
	if x.byKey == nil {
		x.byKey = map[string][]string{}
	}
	if _, ok := x.byKey[key]; !ok {
		x.order = append(x.order, key)
	}
	for _, have := range x.byKey[key] {
		if have == id {
			return
		}
	}
	x.byKey[key] = append(x.byKey[key], id)
}

// afterApply runs the side effects of a stored change, all derived from the difference
// between the list before and after: the assignment index, notifications, thread replies,
// history and WebSocket events. Failures are logged by the helpers: the change is stored.
func (s *Service) afterApply(actorID string, channel *model.Channel, ch *change) {
	if ch.unchanged {
		return
	}
	if ch.seriesChanged() {
		s.afterSeriesChange(channel, ch)
	}
	if !ch.todosChanged() {
		return
	}
	var created []*Todo
	for _, id := range ch.created {
		if t, _ := ch.list.Find(id); t != nil {
			created = append(created, t)
		}
	}
	modified := ch.modified()

	// Assignment index: every todo that may have entered or left someone's "assigned to me".
	index := &ids{}
	for _, t := range created {
		index.add(t.AssigneeID, t.ID)
	}
	for _, b := range ch.deleted {
		index.add(b.AssigneeID, b.ID)
	}
	for _, a := range modified {
		if b := ch.before[a.ID]; b.AssigneeID != a.AssigneeID || b.IsOpen() != a.IsOpen() {
			index.add(b.AssigneeID, a.ID)
			index.add(a.AssigneeID, a.ID)
		}
	}
	for _, userID := range index.order {
		s.indexSync(userID, channel.Id, index.byKey[userID]...)
	}

	// Comments go with their todo, whatever its stored count says (a comment may be stored
	// before its count). A comment stored while the todo was being deleted is removed by the
	// comment's own request, which finds the todo gone (syncCommentCount).
	for _, t := range append(append([]*Todo{}, ch.deleted...), ch.pruned...) {
		s.dropComments(t.ID)
	}

	s.notifier.Send(actorID, channel, s.collectNotices(ch, created, modified))
	s.recordHistory(actorID, ch, created, modified)
	s.publishChanges(actorID, channel, ch, created, modified)
}

func (s *Service) collectNotices(ch *change, created, modified []*Todo) *notices {
	notifyAssignee := s.config().notifyAssignee()
	n := newNotices()
	for _, t := range created {
		switch {
		case !notifyAssignee || !t.IsOpen():
		case t.SeriesID != "":
			// An instance tells its assignee that the time has come, even when they set the
			// series up themselves: that reminder is the point of a recurring todo.
			n.dm(t.AssigneeID, noticeRecurring, t)
		default:
			n.dm(t.AssigneeID, noticeAssigned, t)
		}
		n.thread(noticeCreated, t)
	}
	for _, a := range modified {
		b := ch.before[a.ID]
		if b.Status != a.Status {
			switch {
			case a.Status == StatusDone:
				n.dm(a.CreatorID, noticeCompleted, a)
				n.thread(noticeCompleted, a)
			case a.Status == StatusCancelled:
				n.dm(a.CreatorID, noticeCancelled, a)
				n.thread(noticeCancelled, a)
			default:
				if !b.IsOpen() {
					n.thread(noticeReopened, a)
				}
				if a.Status == StatusBlocked {
					n.dm(a.CreatorID, noticeBlocked, a)
				}
			}
		}
		if notifyAssignee && b.AssigneeID != a.AssigneeID && a.IsOpen() {
			n.dm(b.AssigneeID, noticeUnassigned, a)
			n.dm(a.AssigneeID, noticeAssigned, a)
		}
	}
	for _, b := range ch.deleted {
		n.thread(noticeDeleted, b)
	}
	return n
}

// recordHistory appends an entry to the history of every created, changed, deleted and
// pruned todo.
func (s *Service) recordHistory(actorID string, ch *change, created, modified []*Todo) {
	appendEntry := func(todoID string, entry HistoryEntry, expire bool) {
		if err := s.store.AppendHistory(todoID, ch.channelID, entry, expire); err != nil {
			s.api.LogError("Failed to record todo history", "todo_id", todoID, "err", err.Error())
		}
	}
	for _, t := range created {
		appendEntry(t.ID, HistoryEntry{At: t.CreateAt, ActorID: actorID, Action: historyCreated, Changes: historyChanges(nil, t)}, false)
	}
	for _, a := range modified {
		changes := historyChanges(ch.before[a.ID], a)
		if len(changes) == 0 {
			continue
		}
		appendEntry(a.ID, HistoryEntry{At: a.UpdateAt, ActorID: actorID, Action: historyUpdated, Auto: !ch.asked[a.ID], Changes: changes}, false)
	}
	for _, b := range ch.deleted {
		appendEntry(b.ID, HistoryEntry{At: ch.now, ActorID: actorID, Action: historyDeleted}, true)
	}
	for _, p := range ch.pruned {
		appendEntry(p.ID, HistoryEntry{At: ch.now, ActorID: actorID, Action: historyDeleted, Auto: true}, true)
	}
}

// publishChanges sends todos_changed to the channel and assigned_changed to everyone whose
// "assigned to me" view may show a difference: the assignees, before and after, of every
// created, changed or deleted todo and of its parents, whose subtask progress changed.
func (s *Service) publishChanges(actorID string, channel *model.Channel, ch *change, created, modified []*Todo) {
	revisions := map[string]int64{}
	var changedIDs, deletedIDs []string
	for _, t := range append(append([]*Todo{}, created...), modified...) {
		changedIDs = append(changedIDs, t.ID)
		revisions[t.ID] = t.Revision
	}
	for _, t := range append(append([]*Todo{}, ch.deleted...), ch.pruned...) {
		deletedIDs = append(deletedIDs, t.ID)
	}
	encoded, _ := json.Marshal(revisions)
	// Plugin RPC gob-encodes the payload: strings and numbers only.
	s.api.PublishWebSocketEvent(WSEventTodosChanged, map[string]any{
		"channel_id":       channel.Id,
		"channel_revision": ch.list.Rev,
		"actor_id":         actorID,
		"todo_ids":         strings.Join(changedIDs, ","),
		"deleted_ids":      strings.Join(deletedIDs, ","),
		"revisions":        string(encoded),
	}, &model.WebsocketBroadcast{ChannelId: channel.Id})

	var users []string
	addTodo := func(t *Todo) {
		if t != nil {
			users = append(users, t.AssigneeID)
		}
	}
	affected := func(id string) {
		addTodo(ch.before[id])
		after, _ := ch.list.Find(id)
		addTodo(after)
		if after != nil {
			for _, a := range ch.list.ancestors(id) {
				addTodo(a)
			}
		}
		seen := map[string]bool{id: true}
		for t := ch.before[id]; t != nil && t.ParentID != "" && !seen[t.ParentID]; t = ch.before[t.ParentID] {
			seen[t.ParentID] = true
			// The parent as it is now: its progress is what changed.
			parent, _ := ch.list.Find(t.ParentID)
			addTodo(parent)
		}
	}
	for _, id := range changedIDs {
		affected(id)
	}
	for _, t := range ch.deleted {
		affected(t.ID)
	}
	s.publishAssignedChanged(users...)
}
