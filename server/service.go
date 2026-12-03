package main

import (
	"sort"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	// WSEventTodosChanged tells the members of a channel that its list changed.
	WSEventTodosChanged = "todos_changed"
	// WSEventAssignedChanged tells a user that the todos assigned to them changed.
	WSEventAssignedChanged = "assigned_changed"

	// maxMemberResults bounds the member search used by the assignee picker.
	maxMemberResults = 50
)

// TodoView is a todo as returned to one user.
type TodoView struct {
	*Todo
	CanDelete        bool `json:"can_delete"`
	SubtaskCount     int  `json:"subtask_count"`
	SubtaskDoneCount int  `json:"subtask_done_count"`
}

// ListResponse is a channel's list as returned to one user.
type ListResponse struct {
	ChannelID string      `json:"channel_id"`
	Todos     []*TodoView `json:"todos"`
	OpenCount int         `json:"open_count"`
	DoneCount int         `json:"done_count"`
	CanWrite  bool        `json:"can_write"`
}

// AssignedTodo is an open todo assigned to the requesting user, with where it lives.
type AssignedTodo struct {
	*TodoView
	ChannelDisplayName string `json:"channel_display_name"`
	ChannelName        string `json:"channel_name"`
	ChannelType        string `json:"channel_type"`
	TeamName           string `json:"team_name"`
	// CanWrite: the user may change todos in that channel (it may be archived, or posting
	// restricted), as ListResponse.CanWrite for the channel view.
	CanWrite bool `json:"can_write"`
}

// Member is a channel member offered by the assignee picker.
type Member struct {
	ID        string `json:"id"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Nickname  string `json:"nickname"`
}

// CreateRequest is the input of Service.Create.
type CreateRequest struct {
	Message       string `json:"message"`
	Description   string `json:"description"`
	AssigneeID    string `json:"assignee_id"`
	ParentID      string `json:"parent_id"`
	PostID        string `json:"post_id"`
	ReplyToThread bool   `json:"reply_to_thread"`
}

// UpdateRequest is the input of Service.Update; nil fields stay unchanged.
type UpdateRequest struct {
	Message      *string `json:"message"`
	Description  *string `json:"description"`
	AutoComplete *bool   `json:"auto_complete"`
}

// Service implements the todo operations with their permission checks and side effects.
type Service struct {
	api      MattermostAPI
	store    *Store
	notifier *Notifier
	config   func() *configuration
	now      func() int64
	newID    func() string
}

// NewService creates a Service.
func NewService(api MattermostAPI, store *Store, notifier *Notifier, config func() *configuration) *Service {
	return &Service{
		api:      api,
		store:    store,
		notifier: notifier,
		config:   config,
		now:      model.GetMillis,
		newID:    model.NewId,
	}
}

// --- permissions ---

func (s *Service) channel(channelID string) (*model.Channel, error) {
	if !model.IsValidId(channelID) {
		return nil, notFound("channel not found")
	}
	channel, appErr := s.api.GetChannel(channelID)
	if appErr != nil {
		if appErr.StatusCode == 404 {
			return nil, notFound("channel not found")
		}
		return nil, errors.Wrap(appErr, "failed to load channel")
	}
	return channel, nil
}

func (s *Service) canRead(userID string, channel *model.Channel) bool {
	return s.api.HasPermissionToChannel(userID, channel.Id, model.PermissionReadChannel)
}

func (s *Service) canWrite(userID string, channel *model.Channel) bool {
	return channel.DeleteAt == 0 &&
		s.canRead(userID, channel) &&
		s.api.HasPermissionToChannel(userID, channel.Id, model.PermissionCreatePost)
}

// isModerator reports whether the user may delete anybody's todos in the channel.
func (s *Service) isModerator(userID string, channel *model.Channel) bool {
	if channel.Type == model.ChannelTypeDirect || channel.Type == model.ChannelTypeGroup {
		return true
	}
	return s.api.HasPermissionToChannel(userID, channel.Id, model.PermissionManageChannelRoles) ||
		s.api.HasPermissionTo(userID, model.PermissionManageSystem)
}

func (s *Service) readableChannel(userID, channelID string) (*model.Channel, error) {
	channel, err := s.channel(channelID)
	if err != nil {
		return nil, err
	}
	if !s.canRead(userID, channel) {
		// Same answer as for a missing channel, so channel ids cannot be probed.
		return nil, notFound("channel not found")
	}
	return channel, nil
}

func (s *Service) writableChannel(userID, channelID string) (*model.Channel, error) {
	channel, err := s.readableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	if !s.canWrite(userID, channel) {
		return nil, forbidden("you cannot change the todos of this channel")
	}
	return channel, nil
}

// checkAssignee verifies that assigneeID may be assigned todos in the channel.
func (s *Service) checkAssignee(channel *model.Channel, assigneeID string) error {
	if assigneeID == "" {
		return nil
	}
	if !model.IsValidId(assigneeID) {
		return badRequest("unknown assignee")
	}
	user, appErr := s.api.GetUser(assigneeID)
	if appErr != nil {
		return badRequest("unknown assignee")
	}
	if user.IsBot || user.DeleteAt != 0 {
		return badRequest("this user cannot be assigned todos")
	}
	if _, appErr = s.api.GetChannelMember(channel.Id, assigneeID); appErr != nil {
		return badRequest("the assignee must be a member of the channel")
	}
	return nil
}

// viewer renders todos for one user.
type viewer struct {
	userID    string
	writer    bool
	moderator bool
	counts    map[string][2]int
}

func (s *Service) newViewer(userID string, channel *model.Channel, list *ChannelTodos) *viewer {
	writer := s.canWrite(userID, channel)
	return &viewer{
		userID:    userID,
		writer:    writer,
		moderator: writer && s.isModerator(userID, channel),
		counts:    list.SubtaskCounts(),
	}
}

func (v *viewer) view(todo *Todo) *TodoView {
	n := v.counts[todo.ID]
	return &TodoView{
		Todo:             todo,
		CanDelete:        v.writer && (v.moderator || todo.CreatorID == v.userID),
		SubtaskCount:     n[0],
		SubtaskDoneCount: n[1],
	}
}

// --- events ---

func (s *Service) publishChannelChanged(channelID string) {
	s.api.PublishWebSocketEvent(WSEventTodosChanged,
		map[string]any{"channel_id": channelID},
		&model.WebsocketBroadcast{ChannelId: channelID})
}

func (s *Service) publishAssignedChanged(userIDs ...string) {
	seen := map[string]bool{}
	for _, id := range userIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		s.api.PublishWebSocketEvent(WSEventAssignedChanged, map[string]any{}, &model.WebsocketBroadcast{UserId: id})
	}
}

// indexSync brings the user's assignment index in line with the stored list for these todos.
// The index is secondary data, updated after the channel list; a failure is logged and not
// returned, because the change itself is already stored. See Store.SyncAssignments for why
// concurrent operations cannot leave it wrong.
func (s *Service) indexSync(userID, channelID string, todoIDs ...string) {
	if err := s.store.SyncAssignments(userID, channelID, todoIDs...); err != nil {
		s.api.LogError("Failed to update the assignment index", "user_id", userID, "channel_id", channelID, "err", err.Error())
	}
}

// --- mutations ---

// change is the outcome of one stored update of a channel's list.
type change struct {
	// unchanged: the request asked for the state the todo already had; nothing was stored.
	unchanged bool
	list      *ChannelTodos
	before    map[string]*Todo // every todo of the list before the update
	todoID    string           // the todo the request was about
	primary   *Todo            // that todo after the update; nil if deleted
}

// ancestorAssignees returns the assignees of the requested todo's parents, before and after
// the update. Any change to a todo changes its parents' subtask progress, which their
// assignees see in "assigned to me" even when no status changed.
func (c *change) ancestorAssignees() []string {
	var ids []string
	if c.todoID == "" {
		return ids
	}
	if c.primary != nil {
		for _, a := range c.list.ancestors(c.todoID) {
			ids = append(ids, a.AssigneeID)
		}
	}
	seen := map[string]bool{c.todoID: true}
	for t := c.before[c.todoID]; t != nil && t.ParentID != "" && !seen[t.ParentID]; t = c.before[t.ParentID] {
		seen[t.ParentID] = true
		if parent, _ := c.list.Find(t.ParentID); parent != nil {
			ids = append(ids, parent.AssigneeID)
		}
	}
	return ids
}

// reparentedAssignees returns the assignees of every todo whose parent the update changed:
// the moved todo, but also the subtasks a deleted parent handed up to its own parent.
func (c *change) reparentedAssignees() []string {
	var ids []string
	for _, t := range c.list.Todos {
		if b, ok := c.before[t.ID]; ok && b.ParentID != t.ParentID {
			ids = append(ids, t.AssigneeID)
		}
	}
	return ids
}

// statusFlips returns the todos whose status the update changed, in their new state.
func (c *change) statusFlips() []*Todo {
	var flipped []*Todo
	for _, t := range c.list.Todos {
		if b, ok := c.before[t.ID]; ok && b.IsOpen() != t.IsOpen() {
			flipped = append(flipped, t)
		}
	}
	return flipped
}

// errUnchanged is returned by an update function to say there is nothing to store.
var errUnchanged = errors.New("unchanged")

// update applies fn to the channel's list under the store's compare-and-set loop. todoID, if
// set, must exist; fn receives it (nil when todoID is ""). After fn, completed todos beyond
// the configured number are pruned, never the requested todo itself.
func (s *Service) update(channelID, todoID string, fn func(list *ChannelTodos, todo *Todo) error) (*change, error) {
	if todoID != "" && !model.IsValidId(todoID) {
		return nil, notFound("todo not found")
	}
	maxDone := s.config().maxDoneTodos()
	ch := &change{todoID: todoID}
	_, err := s.store.UpdateChannelTodos(channelID, func(list *ChannelTodos) error {
		ch.list = list
		ch.before = make(map[string]*Todo, len(list.Todos))
		for _, t := range list.Todos {
			ch.before[t.ID] = t.Clone()
		}
		var todo *Todo
		if todoID != "" {
			if todo, _ = list.Find(todoID); todo == nil {
				return notFound("todo not found")
			}
		}
		if ferr := fn(list, todo); ferr != nil {
			return ferr
		}
		list.PruneDone(maxDone, todoID)
		return nil
	})
	if errors.Is(err, errUnchanged) {
		ch.unchanged, err = true, nil
	}
	if err != nil {
		return nil, err
	}
	if todoID != "" {
		ch.primary, _ = ch.list.Find(todoID)
	}
	return ch, nil
}

// afterChange runs the side effects of an update: the assignment index, notifications and
// thread replies for every todo whose status changed (the requested one and any parent that
// auto-completed or reopened), and the WebSocket events. extraAssignees are users whose
// "assigned to me" view changed for other reasons.
func (s *Service) afterChange(actorID string, channel *model.Channel, ch *change, extraAssignees ...string) {
	if ch.unchanged {
		return
	}
	assignees := append([]string{}, extraAssignees...)
	for _, t := range ch.statusFlips() {
		assignees = append(assignees, t.AssigneeID)
		s.indexSync(t.AssigneeID, channel.Id, t.ID)
		if t.IsOpen() {
			s.notifier.ThreadReply("thread.reopened", actorID, t)
		} else {
			s.notifier.Completed(t.CreatorID, actorID, channel, t)
			s.notifier.ThreadReply("thread.completed", actorID, t)
		}
	}
	if ch.primary != nil {
		assignees = append(assignees, ch.primary.AssigneeID)
	}
	assignees = append(assignees, ch.ancestorAssignees()...)
	assignees = append(assignees, ch.reparentedAssignees()...)
	s.publishChannelChanged(channel.Id)
	s.publishAssignedChanged(assignees...)
}

func (s *Service) result(userID string, channel *model.Channel, ch *change) *TodoView {
	return s.newViewer(userID, channel, ch.list).view(ch.primary.Clone())
}

// --- operations ---

// List returns the channel's todos for the user.
func (s *Service) List(userID, channelID string, includeDone bool) (*ListResponse, error) {
	channel, err := s.readableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	list, err := s.store.GetChannelTodos(channelID)
	if err != nil {
		return nil, err
	}
	v := s.newViewer(userID, channel, list)

	resp := &ListResponse{ChannelID: channelID, Todos: []*TodoView{}, CanWrite: v.writer}
	resp.OpenCount, resp.DoneCount = list.Counts()
	for _, t := range list.Ordered(includeDone) {
		resp.Todos = append(resp.Todos, v.view(t))
	}
	return resp, nil
}

// Create adds a todo to the channel, optionally as a subtask of another todo.
func (s *Service) Create(userID, channelID string, req CreateRequest) (*TodoView, error) {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	message, err := validateMessage(req.Message)
	if err != nil {
		return nil, err
	}
	description, err := validateDescription(req.Description)
	if err != nil {
		return nil, err
	}
	if err = s.checkAssignee(channel, req.AssigneeID); err != nil {
		return nil, err
	}
	if req.ParentID != "" && !model.IsValidId(req.ParentID) {
		return nil, badRequest("the parent todo does not exist in this channel")
	}

	now := s.now()
	todo := &Todo{
		ID:          s.newID(),
		ChannelID:   channelID,
		ParentID:    req.ParentID,
		Message:     message,
		Description: description,
		CreatorID:   userID,
		AssigneeID:  req.AssigneeID,
		Status:      StatusOpen,
		CreateAt:    now,
		UpdateAt:    now,
	}
	if req.PostID != "" {
		post, appErr := s.api.GetPost(req.PostID)
		if appErr != nil || post.ChannelId != channelID || post.DeleteAt != 0 {
			return nil, badRequest("the post must belong to this channel")
		}
		todo.PostID = post.Id
		todo.PostPermalink = s.notifier.permalink(post.Id)
		todo.ReplyToThread = req.ReplyToThread
	}

	ch, err := s.update(channelID, "", func(list *ChannelTodos, _ *Todo) error {
		if open, _ := list.Counts(); open >= MaxOpenTodosPerChannel {
			return conflict("this channel already has too many open todos")
		}
		if perr := list.checkParent("", todo.ParentID); perr != nil {
			return perr
		}
		list.Todos = append([]*Todo{todo.Clone()}, list.Todos...)
		list.Reconcile(todo.ID, false, now, userID)
		return nil
	})
	if err != nil {
		return nil, err
	}
	ch.todoID = todo.ID
	ch.primary, _ = ch.list.Find(todo.ID)

	s.indexSync(todo.AssigneeID, channelID, todo.ID)
	s.afterChange(userID, channel, ch)
	if s.config().notifyAssignee() {
		s.notifier.Assigned(todo.AssigneeID, userID, channel, todo)
	}
	s.notifier.ThreadReply("thread.created", userID, todo)
	return s.result(userID, channel, ch), nil
}

// Update edits the message, description and/or AutoComplete flag of a todo.
func (s *Service) Update(userID, channelID, todoID string, req UpdateRequest) (*TodoView, error) {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	var message, description string
	if req.Message != nil {
		if message, err = validateMessage(*req.Message); err != nil {
			return nil, err
		}
	}
	if req.Description != nil {
		if description, err = validateDescription(*req.Description); err != nil {
			return nil, err
		}
	}

	ch, err := s.update(channelID, todoID, func(list *ChannelTodos, todo *Todo) error {
		if req.Message == nil && req.Description == nil && req.AutoComplete == nil {
			return errUnchanged
		}
		now := s.now()
		if req.Message != nil {
			todo.Message = message
		}
		if req.Description != nil {
			todo.Description = description
		}
		if req.AutoComplete != nil && *req.AutoComplete != todo.AutoComplete {
			todo.AutoComplete = *req.AutoComplete
			if !todo.AutoComplete {
				// From now on the status is the people's call: keep it, but never reopen it automatically.
				todo.AutoCompleted = false
			}
			list.Reconcile(todo.ID, true, now, userID)
		}
		todo.UpdateAt = now
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.afterChange(userID, channel, ch)
	return s.result(userID, channel, ch), nil
}

// SetParent makes the todo a subtask of parentID, or a root todo when parentID is "".
func (s *Service) SetParent(userID, channelID, todoID, parentID string) (*TodoView, error) {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	if parentID != "" && !model.IsValidId(parentID) {
		return nil, badRequest("the parent todo does not exist in this channel")
	}

	ch, err := s.update(channelID, todoID, func(list *ChannelTodos, todo *Todo) error {
		if todo.ParentID == parentID {
			return errUnchanged
		}
		if perr := list.checkParent(todo.ID, parentID); perr != nil {
			return perr
		}
		now := s.now()
		oldParentID := todo.ParentID
		todo.ParentID = parentID
		todo.UpdateAt = now
		list.Reconcile(oldParentID, true, now, userID)
		list.Reconcile(todo.ID, false, now, userID)
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.afterChange(userID, channel, ch)
	return s.result(userID, channel, ch), nil
}

// Assign sets or clears the assignee of a todo.
func (s *Service) Assign(userID, channelID, todoID, assigneeID string) (*TodoView, error) {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	if err = s.checkAssignee(channel, assigneeID); err != nil {
		return nil, err
	}

	ch, err := s.update(channelID, todoID, func(_ *ChannelTodos, todo *Todo) error {
		if todo.AssigneeID == assigneeID {
			return errUnchanged
		}
		todo.AssigneeID = assigneeID
		todo.UpdateAt = s.now()
		return nil
	})
	if err != nil {
		return nil, err
	}

	before, after := ch.before[todoID], ch.primary
	if before.AssigneeID != after.AssigneeID {
		s.indexSync(before.AssigneeID, channelID, todoID)
		s.indexSync(after.AssigneeID, channelID, todoID)
		s.afterChange(userID, channel, ch, before.AssigneeID)
		if s.config().notifyAssignee() && after.IsOpen() {
			s.notifier.Unassigned(before.AssigneeID, userID, channel, after)
			s.notifier.Assigned(after.AssigneeID, userID, channel, after)
		}
	}
	return s.result(userID, channel, ch), nil
}

// Complete marks a todo as done. Completing a done todo changes nothing. Parents with
// AutoComplete whose subtasks are now all done complete too.
func (s *Service) Complete(userID, channelID, todoID string) (*TodoView, error) {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}

	ch, err := s.update(channelID, todoID, func(list *ChannelTodos, todo *Todo) error {
		if !todo.IsOpen() {
			return errUnchanged
		}
		now := s.now()
		todo.markDone(now, userID, false)
		list.Reconcile(todo.ID, false, now, userID)
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.afterChange(userID, channel, ch)
	return s.result(userID, channel, ch), nil
}

// Reopen marks a done todo as open again. Reopening an open todo changes nothing. Parents that
// were auto-completed reopen too.
func (s *Service) Reopen(userID, channelID, todoID string) (*TodoView, error) {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}

	ch, err := s.update(channelID, todoID, func(list *ChannelTodos, todo *Todo) error {
		if todo.IsOpen() {
			return errUnchanged
		}
		if open, _ := list.Counts(); open >= MaxOpenTodosPerChannel {
			return conflict("this channel already has too many open todos")
		}
		now := s.now()
		todo.markOpen(now)
		list.Reconcile(todo.ID, false, now, userID)
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.afterChange(userID, channel, ch)
	return s.result(userID, channel, ch), nil
}

// Delete removes a todo; its subtasks move up to its parent. Only its creator and moderators
// may delete it.
func (s *Service) Delete(userID, channelID, todoID string) error {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return err
	}
	moderator := s.isModerator(userID, channel)

	ch, err := s.update(channelID, todoID, func(list *ChannelTodos, todo *Todo) error {
		if !moderator && todo.CreatorID != userID {
			return forbidden("only the creator of a todo or a channel admin can delete it")
		}
		parentID := todo.ParentID
		_, i := list.Find(todo.ID)
		list.Remove(i)
		list.Reconcile(parentID, true, s.now(), userID)
		return nil
	})
	if err != nil {
		return err
	}

	deleted := ch.before[todoID]
	s.indexSync(deleted.AssigneeID, channelID, todoID)
	s.afterChange(userID, channel, ch, deleted.AssigneeID)
	s.notifier.ThreadReply("thread.deleted", userID, deleted)
	return nil
}

// Members returns active, non-bot channel members matching term, for the assignee picker.
func (s *Service) Members(userID, channelID, term string) ([]*Member, error) {
	if _, err := s.readableChannel(userID, channelID); err != nil {
		return nil, err
	}

	var users []*model.User
	var appErr *model.AppError
	term = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(term), "@"))
	if term == "" {
		users, appErr = s.api.GetUsersInChannel(channelID, "username", 0, maxMemberResults*2)
	} else {
		users, appErr = s.api.SearchUsers(&model.UserSearch{Term: term, InChannelId: channelID, Limit: maxMemberResults * 2})
	}
	if appErr != nil {
		return nil, errors.Wrap(appErr, "failed to load channel members")
	}

	// The plugin API returns full names regardless of the privacy setting; apply it here.
	showFullName := true
	if cfg := s.api.GetConfig(); cfg != nil && cfg.PrivacySettings.ShowFullName != nil {
		showFullName = *cfg.PrivacySettings.ShowFullName
	}

	members := []*Member{}
	for _, u := range users {
		if u.IsBot || u.DeleteAt != 0 {
			continue
		}
		m := &Member{ID: u.Id, Username: u.Username, Nickname: u.Nickname}
		if showFullName {
			m.FirstName, m.LastName = u.FirstName, u.LastName
		}
		members = append(members, m)
		if len(members) == maxMemberResults {
			break
		}
	}
	return members, nil
}

// Assigned returns the open todos assigned to the user in channels they can still read,
// newest first, and drops index entries that no longer match.
func (s *Service) Assigned(userID string) ([]*AssignedTodo, error) {
	refs, err := s.store.GetAssignments(userID)
	if err != nil {
		return nil, err
	}

	byChannel := map[string][]string{}
	var channelOrder []string
	for _, r := range refs {
		if _, ok := byChannel[r.ChannelID]; !ok {
			channelOrder = append(channelOrder, r.ChannelID)
		}
		byChannel[r.ChannelID] = append(byChannel[r.ChannelID], r.TodoID)
	}

	result := []*AssignedTodo{}
	for _, channelID := range channelOrder {
		todoIDs := byChannel[channelID]
		channel, cerr := s.channel(channelID)
		if cerr != nil {
			if _, isAPI := asAPIError(cerr); isAPI {
				// The channel is gone: nothing can be in it any more.
				if rerr := s.store.RemoveAssignments(userID, channelID, todoIDs...); rerr != nil {
					s.api.LogWarn("Failed to clean the assignment index", "user_id", userID, "err", rerr.Error())
				}
			} else {
				s.api.LogWarn("Failed to load a channel of the assignment index", "channel_id", channelID, "err", cerr.Error())
			}
			continue
		}
		if !s.canRead(userID, channel) {
			continue
		}
		list, lerr := s.store.GetChannelTodos(channelID)
		if lerr != nil {
			s.api.LogWarn("Failed to load todos of the assignment index", "channel_id", channelID, "err", lerr.Error())
			continue
		}

		v := s.newViewer(userID, channel, list)
		displayName, teamName := s.channelNames(userID, channel)
		canWrite := s.canWrite(userID, channel)
		var stale []string
		for _, todoID := range todoIDs {
			todo, _ := list.Find(todoID)
			if todo == nil || !todo.IsOpen() || todo.AssigneeID != userID {
				stale = append(stale, todoID)
				continue
			}
			result = append(result, &AssignedTodo{
				TodoView:           v.view(todo),
				ChannelDisplayName: displayName,
				ChannelName:        channel.Name,
				ChannelType:        string(channel.Type),
				TeamName:           teamName,
				CanWrite:           canWrite,
			})
		}
		if len(stale) > 0 {
			// Re-checked against the stored list inside the index update, so a todo reopened
			// or reassigned to the user meanwhile is kept.
			s.indexSync(userID, channelID, stale...)
		}
	}

	sort.SliceStable(result, func(i, j int) bool { return result[i].CreateAt > result[j].CreateAt })
	return result, nil
}

// channelNames returns how the user sees the channel's name, and its team's name.
func (s *Service) channelNames(userID string, channel *model.Channel) (displayName, teamName string) {
	displayName = channel.DisplayName
	if channel.Type == model.ChannelTypeDirect {
		otherID := channel.GetOtherUserIdForDM(userID)
		if otherID == "" {
			otherID = userID
		}
		if other, appErr := s.api.GetUser(otherID); appErr == nil {
			displayName = other.Username
		}
	}
	if channel.TeamId != "" {
		if team, appErr := s.api.GetTeam(channel.TeamId); appErr == nil {
			teamName = team.Name
		}
	}
	return displayName, teamName
}
