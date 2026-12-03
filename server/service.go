package main

import (
	"net/http"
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
	CanDelete bool `json:"can_delete"`
	// SubtaskCount and SubtaskDoneCount are the todo's direct subtasks that are not cancelled,
	// and of those the done ones.
	SubtaskCount     int `json:"subtask_count"`
	SubtaskDoneCount int `json:"subtask_done_count"`
	// ParentMessage is the first line of the parent's message, for showing a subtask out of
	// its tree (a list page, "assigned to me"). "" for a top-level todo.
	ParentMessage string `json:"parent_message,omitempty"`
}

// ListResponse is a channel's list, or part of it, as returned to one user.
type ListResponse struct {
	ChannelID string `json:"channel_id"`
	// Revision is the channel's list revision: it grows with every change of the list.
	Revision  int64       `json:"revision"`
	Todos     []*TodoView `json:"todos"`
	OpenCount int         `json:"open_count"` // active todos of the channel
	DoneCount int         `json:"done_count"` // closed (done or cancelled) todos of the channel
	CanWrite  bool        `json:"can_write"`
	// SeriesCount is the number of the channel's recurring series.
	SeriesCount int `json:"series_count"`
	// Total is the number of units of the requested view, all pages together (see ListQuery);
	// absent for views that are not paginated.
	Total *int `json:"total,omitempty"`
}

// List views of ListQuery.Status.
const (
	viewActive = "active"
	viewClosed = "closed"
)

// ListQuery selects a channel list view. Without Status, the legacy view: the active todos
// and, with IncludeDone, the closed ones, all of them. With Status, a page of the active view
// (units are trees, see ChannelTodos.ActivePage) or of the closed view.
type ListQuery struct {
	Status      string
	IncludeDone bool
	Page        page
}

// AssignedTodo is an active todo assigned to the requesting user, with where it lives.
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
	IsBot     bool   `json:"is_bot,omitempty"`
}

// CreateRequest is the input of Service.Create.
type CreateRequest struct {
	Message       string `json:"message"`
	Description   string `json:"description"`
	AssigneeID    string `json:"assignee_id"`
	ParentID      string `json:"parent_id"`
	PostID        string `json:"post_id"`
	ReplyToThread bool   `json:"reply_to_thread"`
	AutoComplete  bool   `json:"auto_complete"`
	Status        string `json:"status"`
	BlockedReason string `json:"blocked_reason"`
	Result        string `json:"result"`
	ExternalRef   string `json:"external_ref"`
	// CreatorID lets a bot create the todo for a member of the channel (see checkOnBehalf).
	CreatorID string `json:"creator_id"`
}

// UpdateRequest is the input of Service.Update; nil fields stay unchanged.
type UpdateRequest struct {
	Message          *string `json:"message"`
	Description      *string `json:"description"`
	AutoComplete     *bool   `json:"auto_complete"`
	Result           *string `json:"result"`
	ExternalRef      *string `json:"external_ref"`
	ExpectedRevision *int64  `json:"expected_revision"`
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
		return nil, lookupFailed(appErr, notFound("channel not found"), "the channel")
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

// assignable reports whether the user may be offered or given todos: active people, and bots
// other than the plugin's own (it only sends notifications).
func (s *Service) assignable(user *model.User) bool {
	return user.DeleteAt == 0 && !(user.IsBot && user.Id == s.notifier.botID())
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
		return lookupFailed(appErr, badRequest("unknown assignee"), "the assignee")
	}
	if !s.assignable(user) {
		return badRequest("this user cannot be assigned todos")
	}
	if _, appErr = s.api.GetChannelMember(channel.Id, assigneeID); appErr != nil {
		return lookupFailed(appErr, badRequest("the assignee must be a member of the channel"), "the assignee's membership")
	}
	return nil
}

// checkOnBehalf verifies that the actor may create a todo (or write a comment) for userID:
// anybody may name themselves, and only a bot may name someone else, an active member of the
// channel. A person naming somebody else would put words in their mouth; a bot doing it is an
// agent recording who asked for the work.
func (s *Service) checkOnBehalf(actorID string, channel *model.Channel, userID string) error {
	if userID == actorID {
		return nil
	}
	actor, appErr := s.api.GetUser(actorID)
	if appErr != nil {
		return errors.Wrap(appErr, "failed to load the requesting user")
	}
	if !actor.IsBot {
		return forbidden("only a bot can act for another user")
	}
	if !model.IsValidId(userID) {
		return badRequest("unknown user to act for")
	}
	user, appErr := s.api.GetUser(userID)
	if appErr != nil {
		return lookupFailed(appErr, badRequest("unknown user to act for"), "the user to act for")
	}
	if !s.assignable(user) {
		return badRequest("a bot cannot act for this user")
	}
	if _, appErr = s.api.GetChannelMember(channel.Id, userID); appErr != nil {
		return lookupFailed(appErr, badRequest("the user to act for must be a member of the channel"), "the membership of the user to act for")
	}
	// What the bot writes for someone must be something they could write themselves.
	if !s.canWrite(userID, channel) {
		return forbidden("the user to act for cannot change the todos of this channel")
	}
	return nil
}

// lookupFailed is the answer to a failed lookup: missing, when the thing does not exist, which
// is the caller's mistake; otherwise the lookup itself failed, a server error, so that a caller
// retries instead of taking it as a final answer about its request.
func lookupFailed(appErr *model.AppError, missing error, what string) error {
	if appErr.StatusCode == http.StatusNotFound {
		return missing
	}
	return errors.Wrap(appErr, "failed to load "+what)
}

// viewer renders todos for one user.
type viewer struct {
	userID    string
	writer    bool
	moderator bool
	counts    map[string][2]int
	messages  map[string]string // todo id -> message, to name parents
}

func (s *Service) newViewer(userID string, channel *model.Channel, list *ChannelTodos) *viewer {
	writer := s.canWrite(userID, channel)
	messages := make(map[string]string, len(list.Todos))
	for _, t := range list.Todos {
		messages[t.ID] = t.Message
	}
	return &viewer{
		userID:    userID,
		writer:    writer,
		moderator: writer && s.isModerator(userID, channel),
		counts:    list.SubtaskCounts(),
		messages:  messages,
	}
}

func (v *viewer) view(todo *Todo) *TodoView {
	n := v.counts[todo.ID]
	view := &TodoView{
		Todo:             todo,
		CanDelete:        v.writer && (v.moderator || todo.createdBy(v.userID)),
		SubtaskCount:     n[0],
		SubtaskDoneCount: n[1],
	}
	if message, ok := v.messages[todo.ParentID]; ok && todo.ParentID != "" {
		view.ParentMessage = parentLabel(message)
	}
	return view
}

// maxParentLabelRunes bounds TodoView.ParentMessage.
const maxParentLabelRunes = 100

// parentLabel is the first line of a todo's message, shortened, to name it as a parent.
func parentLabel(message string) string {
	line, _, _ := strings.Cut(message, "\n")
	line = strings.TrimSpace(line)
	if runes := []rune(line); len(runes) > maxParentLabelRunes {
		line = string(runes[:maxParentLabelRunes-1]) + "…"
	}
	return line
}

// --- events ---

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
// concurrent successful syncs cannot leave it wrong. A later channel list load repairs a
// failed sync for its viewer through ReconcileChannelAssignments.
func (s *Service) indexSync(userID, channelID string, todoIDs ...string) {
	if err := s.store.SyncAssignments(userID, channelID, todoIDs...); err != nil {
		s.api.LogError("Failed to update the assignment index", "user_id", userID, "channel_id", channelID, "err", err.Error())
	}
}

// --- operations ---

// List returns the channel's todos for the user: the active ones, and with includeDone the
// closed ones too.
func (s *Service) List(userID, channelID string, includeDone bool) (*ListResponse, error) {
	return s.ListView(userID, channelID, ListQuery{IncludeDone: includeDone, Page: page{limit: -1}})
}

// ListView returns a view of the channel's todos for the user, see ListQuery.
func (s *Service) ListView(userID, channelID string, q ListQuery) (*ListResponse, error) {
	if q.Status != "" && q.Status != viewActive && q.Status != viewClosed {
		return nil, badRequest(`unknown status; use "active" or "closed"`)
	}
	channel, err := s.readableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	list, repaired, err := s.store.ReconcileChannelAssignments(userID, channelID)
	if err != nil {
		// The index is secondary: a failed repair must not hide the authoritative list.
		// Nothing is acknowledged or queued in memory; a later list load retries it.
		s.api.LogWarn("Failed to reconcile the assignment index", "user_id", userID, "channel_id", channelID, "err", err.Error())
		list, err = s.store.GetChannelTodos(channelID)
		if err != nil {
			return nil, err
		}
	}
	if repaired {
		s.publishAssignedChanged(userID)
	}
	var todos []*Todo
	var total int
	switch q.Status {
	case "":
		return s.listResponse(userID, channel, list, list.Ordered(q.IncludeDone)), nil
	case viewActive:
		todos, total = list.ActivePage(q.Page)
	default:
		todos, total = list.ClosedPage(q.Page)
	}
	resp := s.listResponse(userID, channel, list, todos)
	resp.Total = &total
	return resp, nil
}

// Create adds a todo to the channel, optionally as a subtask of another todo.
func (s *Service) Create(userID, channelID string, req CreateRequest) (*TodoView, error) {
	op := Operation{
		Op:            opCreate,
		Message:       &req.Message,
		BlockedReason: req.BlockedReason,
		Status:        req.Status,
		PostID:        req.PostID,
		ReplyToThread: req.ReplyToThread,
	}
	if req.Description != "" {
		op.Description = &req.Description
	}
	if req.AssigneeID != "" {
		op.AssigneeID = &req.AssigneeID
	}
	if req.ParentID != "" {
		op.ParentID = &req.ParentID
	}
	if req.AutoComplete {
		op.AutoComplete = &req.AutoComplete
	}
	if req.Result != "" {
		op.Result = &req.Result
	}
	if req.ExternalRef != "" {
		op.ExternalRef = &req.ExternalRef
	}
	op.CreatorID = req.CreatorID
	return s.single(userID, channelID, op, false)
}

// Update edits the message, description, result, external reference and/or AutoComplete flag
// of a todo.
func (s *Service) Update(userID, channelID, todoID string, req UpdateRequest) (*TodoView, error) {
	return s.single(userID, channelID, Operation{
		Op:               opUpdate,
		TodoID:           todoID,
		ExpectedRevision: req.ExpectedRevision,
		Message:          req.Message,
		Description:      req.Description,
		AutoComplete:     req.AutoComplete,
		Result:           req.Result,
		ExternalRef:      req.ExternalRef,
	}, false)
}

// The single-todo writes below take an optional expected revision: when given, the write is
// refused with revision_mismatch unless the todo's revision is still that one.

// expected returns the optional expected revision as an operation field.
func expected(revision []int64) *int64 {
	if len(revision) == 0 {
		return nil
	}
	r := revision[0]
	return &r
}

// SetParent makes the todo a subtask of parentID, or a root todo when parentID is "".
func (s *Service) SetParent(userID, channelID, todoID, parentID string, expectedRevision ...int64) (*TodoView, error) {
	return s.single(userID, channelID, Operation{Op: opSetParent, TodoID: todoID, ParentID: &parentID, ExpectedRevision: expected(expectedRevision)}, false)
}

// Assign sets or clears the assignee of a todo.
func (s *Service) Assign(userID, channelID, todoID, assigneeID string, expectedRevision ...int64) (*TodoView, error) {
	return s.single(userID, channelID, Operation{Op: opAssign, TodoID: todoID, AssigneeID: &assigneeID, ExpectedRevision: expected(expectedRevision)}, false)
}

// SetStatus moves a todo to a status; blockedReason is required for, and only for, blocked.
// Parents with AutoComplete follow.
func (s *Service) SetStatus(userID, channelID, todoID, status, blockedReason string, expectedRevision ...int64) (*TodoView, error) {
	return s.single(userID, channelID, Operation{Op: opSetStatus, TodoID: todoID, Status: status, BlockedReason: blockedReason, ExpectedRevision: expected(expectedRevision)}, false)
}

// Complete marks a todo as done. Completing a done todo changes nothing. Parents with
// AutoComplete whose subtasks are now all done complete too.
func (s *Service) Complete(userID, channelID, todoID string, expectedRevision ...int64) (*TodoView, error) {
	return s.SetStatus(userID, channelID, todoID, StatusDone, "", expectedRevision...)
}

// Reopen makes a closed todo open again. Reopening an active todo changes nothing. Parents
// that were auto-completed reopen too.
func (s *Service) Reopen(userID, channelID, todoID string, expectedRevision ...int64) (*TodoView, error) {
	return s.single(userID, channelID, Operation{Op: opSetStatus, TodoID: todoID, Status: StatusOpen, ExpectedRevision: expected(expectedRevision)}, true)
}

// Delete removes a todo; its subtasks move up to its parent. Only its creator and moderators
// may delete it.
func (s *Service) Delete(userID, channelID, todoID string, expectedRevision ...int64) error {
	_, err := s.single(userID, channelID, Operation{Op: opDelete, TodoID: todoID, ExpectedRevision: expected(expectedRevision)}, false)
	return err
}

// Members returns active channel members matching term, for the assignee picker: people and
// bots, except the plugin's own bot.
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
		if !s.assignable(u) {
			continue
		}
		m := &Member{ID: u.Id, Username: u.Username, Nickname: u.Nickname, IsBot: u.IsBot}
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

// Assigned returns the active todos assigned to the user in channels they can still read,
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
