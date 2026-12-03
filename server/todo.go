package main

import (
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	// StatusOpen marks a todo that still has to be done and nobody has started ("planned").
	StatusOpen = "open"
	// StatusInProgress marks a todo somebody is working on.
	StatusInProgress = "in_progress"
	// StatusBlocked marks a todo that cannot go on; BlockedReason says why.
	StatusBlocked = "blocked"
	// StatusDone marks a completed todo.
	StatusDone = "done"
	// StatusCancelled marks a todo that will not be done.
	StatusCancelled = "cancelled"

	// MaxMessageLength is the maximum length, in characters, of a todo's message.
	MaxMessageLength = 4000
	// MaxDescriptionLength is the maximum length, in characters, of a todo's description.
	MaxDescriptionLength = 16000
	// MaxResultLength is the maximum length, in characters, of a todo's result.
	MaxResultLength = 4000
	// MaxBlockedReasonLength is the maximum length, in characters, of a blocked todo's reason.
	MaxBlockedReasonLength = 1000
	// MaxExternalRefLength is the maximum length, in characters, of a todo's external reference.
	MaxExternalRefLength = 256
	// MaxOpenTodosPerChannel bounds the open todos one channel can hold.
	MaxOpenTodosPerChannel = 1000
	// MaxTreeDepth bounds how many levels a tree of subtasks may have (a root todo is level 1).
	MaxTreeDepth = 10
	// MaxCommentLength is the maximum length, in characters, of a comment.
	MaxCommentLength = 4000
	// MaxCommentsPerTodo bounds the comments of one todo.
	MaxCommentsPerTodo = 500
	// MaxPageSize bounds the limit of a paginated list. Clients grow the limit to show more (see
	// DESIGN.md, Pages), so it covers every view: the open todos and the comments of one todo.
	MaxPageSize = 1000
)

// Todo is one item of a channel's shared todo list. Todos of a channel form a forest through
// ParentID; a parent is always in the same channel.
type Todo struct {
	ID            string `json:"id"`
	ChannelID     string `json:"channel_id"`
	ParentID      string `json:"parent_id,omitempty"`
	Message       string `json:"message"`
	Description   string `json:"description,omitempty"`
	PostID        string `json:"post_id,omitempty"`
	PostPermalink string `json:"post_permalink,omitempty"`
	ReplyToThread bool   `json:"reply_to_thread,omitempty"`
	CreatorID     string `json:"creator_id"`
	// CreatedVia is the bot that created the todo on behalf of CreatorID; "" when the creator
	// created it themselves.
	CreatedVia string `json:"created_via,omitempty"`
	AssigneeID string `json:"assignee_id,omitempty"`
	Status     string `json:"status"`
	// AutoComplete: the todo completes itself when all its subtasks are done.
	AutoComplete bool `json:"auto_complete,omitempty"`
	// AutoCompleted: the todo was completed by AutoComplete, not by a person, so it reopens
	// when one of its subtasks is reopened or an open subtask is added.
	AutoCompleted bool   `json:"auto_completed,omitempty"`
	BlockedReason string `json:"blocked_reason,omitempty"`
	Result        string `json:"result,omitempty"`
	// ExternalRef is a caller's stable identifier, unique among the channel's todos.
	ExternalRef string `json:"external_ref,omitempty"`
	CreateAt    int64  `json:"create_at"`
	UpdateAt    int64  `json:"update_at"`
	CompletedAt int64  `json:"completed_at,omitempty"`
	CompletedBy string `json:"completed_by,omitempty"`
	// Revision grows by one with every change of the todo, automatic ones included. Callers
	// pass it back as expected_revision to make sure they change what they have seen.
	Revision  int64  `json:"revision"`
	UpdatedBy string `json:"updated_by,omitempty"`
	// CommentCount is the number of the todo's comments. Comments are not part of the todo's
	// content: adding one changes neither Revision nor UpdateAt (see comments.go).
	CommentCount int `json:"comment_count,omitempty"`
	// SeriesID is the recurring series that created the todo, and OccurrenceAt (ms) the
	// occurrence it is for; both "" / 0 for a todo somebody created directly.
	SeriesID     string `json:"series_id,omitempty"`
	OccurrenceAt int64  `json:"occurrence_at,omitempty"`
}

// validStatus reports whether status is one of the known statuses.
func validStatus(status string) bool {
	switch status {
	case StatusOpen, StatusInProgress, StatusBlocked, StatusDone, StatusCancelled:
		return true
	}
	return false
}

// isActiveStatus reports whether a todo with this status still has to be done.
func isActiveStatus(status string) bool {
	return status != StatusDone && status != StatusCancelled
}

// IsOpen reports whether the todo is active (open, in progress or blocked), i.e. still has to
// be done; done and cancelled todos are closed.
func (t *Todo) IsOpen() bool {
	return isActiveStatus(t.Status)
}

// createdBy reports whether the user created the todo: as its creator, or as the bot that
// created it for the creator.
func (t *Todo) createdBy(userID string) bool {
	return userID != "" && (t.CreatorID == userID || t.CreatedVia == userID)
}

// Clone returns a copy of the todo.
func (t *Todo) Clone() *Todo {
	c := *t
	return &c
}

// sameContent reports whether a and b differ only in their change bookkeeping (revision,
// update time and author), i.e. whether going from a to b is no change at all.
func sameContent(a, b *Todo) bool {
	x, y := *a, *b
	x.Revision, x.UpdateAt, x.UpdatedBy = 0, 0, ""
	y.Revision, y.UpdateAt, y.UpdatedBy = 0, 0, ""
	return x == y
}

// setStatus moves the todo to status. reason is kept only for StatusBlocked. Closing records
// when and by whom; auto marks a completion done by AutoComplete rather than by a person.
func (t *Todo) setStatus(status, reason string, now int64, by string, auto bool) {
	t.Status = status
	t.BlockedReason = ""
	if status == StatusBlocked {
		t.BlockedReason = reason
	}
	if isActiveStatus(status) {
		t.CompletedAt = 0
		t.CompletedBy = ""
		t.AutoCompleted = false
		return
	}
	t.CompletedAt = now
	t.CompletedBy = by
	t.AutoCompleted = auto && status == StatusDone
}

// ChannelTodos is the stored list of one channel. Rev grows with every stored write.
//
// Series, the channel's recurring series, live in the same value so that creating an instance
// and advancing its series is one atomic write: an occurrence can never yield two instances.
type ChannelTodos struct {
	Rev    int64     `json:"rev"`
	Todos  []*Todo   `json:"todos"`
	Series []*Series `json:"series,omitempty"`
}

// FindSeries returns the series with the given id and its index, or nil and -1.
func (c *ChannelTodos) FindSeries(seriesID string) (*Series, int) {
	if seriesID == "" {
		return nil, -1
	}
	for i, s := range c.Series {
		if s.ID == seriesID {
			return s, i
		}
	}
	return nil, -1
}

// FindByExternalRef returns the todo with the given external reference, or nil.
func (c *ChannelTodos) FindByExternalRef(ref string) *Todo {
	if ref == "" {
		return nil
	}
	for _, t := range c.Todos {
		if t.ExternalRef == ref {
			return t
		}
	}
	return nil
}

// Find returns the todo with the given id and its index, or nil and -1.
func (c *ChannelTodos) Find(todoID string) (*Todo, int) {
	if todoID == "" {
		return nil, -1
	}
	for i, t := range c.Todos {
		if t.ID == todoID {
			return t, i
		}
	}
	return nil, -1
}

// Children returns the direct subtasks of the todo.
func (c *ChannelTodos) Children(todoID string) []*Todo {
	var children []*Todo
	for _, t := range c.Todos {
		if t.ParentID == todoID && todoID != "" {
			children = append(children, t)
		}
	}
	return children
}

// SubtaskCounts returns, per todo id, how many direct subtasks it has and how many are done.
// Cancelled subtasks are not counted: they will not be done, so they are not part of progress.
func (c *ChannelTodos) SubtaskCounts() map[string][2]int {
	counts := map[string][2]int{}
	for _, t := range c.Todos {
		if t.ParentID == "" || t.Status == StatusCancelled {
			continue
		}
		n := counts[t.ParentID]
		n[0]++
		if t.Status == StatusDone {
			n[1]++
		}
		counts[t.ParentID] = n
	}
	return counts
}

// ancestors returns the chain of parents of the todo, nearest first. It stops at a missing
// parent and never loops, even on corrupted data.
func (c *ChannelTodos) ancestors(todoID string) []*Todo {
	var chain []*Todo
	seen := map[string]bool{todoID: true}
	t, _ := c.Find(todoID)
	for t != nil && t.ParentID != "" && !seen[t.ParentID] {
		seen[t.ParentID] = true
		parent, _ := c.Find(t.ParentID)
		if parent == nil {
			break
		}
		chain = append(chain, parent)
		t = parent
	}
	return chain
}

// IsAncestorOrSelf reports whether ancestorID is todoID or one of its ancestors.
func (c *ChannelTodos) IsAncestorOrSelf(ancestorID, todoID string) bool {
	if ancestorID == todoID {
		return true
	}
	for _, a := range c.ancestors(todoID) {
		if a.ID == ancestorID {
			return true
		}
	}
	return false
}

// Level returns the todo's depth: 1 for a root todo.
func (c *ChannelTodos) Level(todoID string) int {
	return len(c.ancestors(todoID)) + 1
}

// SubtreeHeight returns the number of levels of the todo's subtree, 1 for a todo without subtasks.
func (c *ChannelTodos) SubtreeHeight(todoID string) int {
	return c.subtreeHeight(todoID, map[string]bool{})
}

func (c *ChannelTodos) subtreeHeight(todoID string, seen map[string]bool) int {
	if seen[todoID] {
		return 0
	}
	seen[todoID] = true
	height := 1
	for _, child := range c.Children(todoID) {
		if h := c.subtreeHeight(child.ID, seen) + 1; h > height {
			height = h
		}
	}
	return height
}

// Subtree returns the todo followed by all its descendants, depth-first, siblings oldest
// first. It never loops, even on corrupted data.
func (c *ChannelTodos) Subtree(todoID string) []*Todo {
	root, _ := c.Find(todoID)
	if root == nil {
		return nil
	}
	children := map[string][]*Todo{}
	for _, t := range c.Todos {
		if t.ParentID != "" {
			children[t.ParentID] = append(children[t.ParentID], t)
		}
	}
	seen := map[string]bool{}
	var out []*Todo
	var walk func(t *Todo)
	walk = func(t *Todo) {
		if seen[t.ID] {
			return
		}
		seen[t.ID] = true
		out = append(out, t)
		kids := children[t.ID]
		sort.SliceStable(kids, func(i, j int) bool { return kids[i].CreateAt < kids[j].CreateAt })
		for _, k := range kids {
			walk(k)
		}
	}
	walk(root)
	return out
}

// Remove deletes the todo at index i. Its subtasks move up to its parent.
func (c *ChannelTodos) Remove(i int) {
	removed := c.Todos[i]
	for _, t := range c.Todos {
		if t.ParentID == removed.ID {
			t.ParentID = removed.ParentID
		}
	}
	c.Todos = append(c.Todos[:i], c.Todos[i+1:]...)
}

// Reconcile updates the status of todos with AutoComplete along the chain that starts at
// fromID (if includeSelf) or at its parent, walking up to the root. Cancelled subtasks do not
// count; of the others:
//   - an active todo whose counted subtasks are all done becomes done (auto-completed by actor);
//   - an auto-completed todo with an active counted subtask becomes open again.
//
// A todo whose subtasks are all cancelled is left alone, todos completed by a person are never
// reopened automatically, and a cancelled todo is never changed.
func (c *ChannelTodos) Reconcile(fromID string, includeSelf bool, now int64, actor string) {
	var chain []*Todo
	if includeSelf {
		if t, _ := c.Find(fromID); t != nil {
			chain = append(chain, t)
		}
	}
	chain = append(chain, c.ancestors(fromID)...)

	for _, t := range chain {
		if !t.AutoComplete || t.Status == StatusCancelled {
			continue
		}
		counted, active := 0, false
		for _, child := range c.Children(t.ID) {
			if child.Status == StatusCancelled {
				continue
			}
			counted++
			if child.IsOpen() {
				active = true
			}
		}
		if counted == 0 {
			continue
		}
		switch {
		case !active && t.IsOpen():
			t.setStatus(StatusDone, "", now, actor, true)
		case active && t.Status == StatusDone && t.AutoCompleted:
			t.setStatus(StatusOpen, "", now, actor, false)
		}
	}
}

// Counts returns the number of active and closed todos.
func (c *ChannelTodos) Counts() (open, done int) {
	for _, t := range c.Todos {
		if t.IsOpen() {
			open++
		} else {
			done++
		}
	}
	return open, done
}

// PruneDone keeps at most maxDone closed todos, removing the ones closed longest ago. Closed
// todos that are still part of a tree in use (they have subtasks, or their parent is active)
// are kept regardless, so a tree never loses pieces while someone works on it. Todos in keep
// are never pruned: the current request is about them, and their side effects (notifications,
// thread replies) are still to be sent. It returns the removed todos.
func (c *ChannelTodos) PruneDone(maxDone int, keep map[string]bool) []*Todo {
	if maxDone < 0 {
		maxDone = 0
	}
	_, done := c.Counts()
	if done <= maxDone {
		return nil
	}

	hasChildren := map[string]bool{}
	for _, t := range c.Todos {
		if t.ParentID != "" {
			hasChildren[t.ParentID] = true
		}
	}
	var candidates []*Todo
	for _, t := range c.Todos {
		if t.IsOpen() || hasChildren[t.ID] || keep[t.ID] {
			continue
		}
		if parent, _ := c.Find(t.ParentID); parent != nil && parent.IsOpen() {
			continue
		}
		candidates = append(candidates, t)
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].CompletedAt < candidates[j].CompletedAt })

	excess := done - maxDone
	if excess > len(candidates) {
		excess = len(candidates)
	}
	removed := candidates[:excess]
	drop := make(map[string]bool, len(removed))
	for _, t := range removed {
		drop[t.ID] = true
	}
	kept := c.Todos[:0]
	for _, t := range c.Todos {
		if !drop[t.ID] {
			kept = append(kept, t)
		}
	}
	c.Todos = kept
	return removed
}

// Ordered returns the active todos in stored order (newest first), followed, when includeDone
// is set, by the closed todos, most recently closed first.
func (c *ChannelTodos) Ordered(includeDone bool) []*Todo {
	result := make([]*Todo, 0, len(c.Todos))
	var done []*Todo
	for _, t := range c.Todos {
		if t.IsOpen() {
			result = append(result, t)
		} else if includeDone {
			done = append(done, t)
		}
	}
	sort.SliceStable(done, func(i, j int) bool { return done[i].CompletedAt > done[j].CompletedAt })
	return append(result, done...)
}

// page is a slice of a list view: limit < 0 means all units from offset on.
type page struct {
	offset, limit int
}

// bounds returns the [from, to) range of the page within n units.
func (p page) bounds(n int) (from, to int) {
	from = min(p.offset, n)
	to = n
	if p.limit >= 0 {
		to = min(from+p.limit, n)
	}
	return from, to
}

// ActivePage returns a page of the active todos, by tree: a unit is a top-level active todo
// (one whose parent is not an active todo), newest first, followed by all its active
// descendants, depth-first and siblings oldest first, as the panel shows them. total is the
// number of units. A page never cuts a tree in two.
func (c *ChannelTodos) ActivePage(p page) (todos []*Todo, total int) {
	active := map[string]bool{}
	for _, t := range c.Todos {
		if t.IsOpen() {
			active[t.ID] = true
		}
	}
	children := map[string][]*Todo{}
	var roots []*Todo
	for _, t := range c.Todos {
		if !active[t.ID] {
			continue
		}
		if t.ParentID != "" && t.ParentID != t.ID && active[t.ParentID] {
			children[t.ParentID] = append(children[t.ParentID], t)
		} else {
			roots = append(roots, t)
		}
	}
	seen := map[string]bool{}
	var walk func(t *Todo, unit []*Todo) []*Todo
	walk = func(t *Todo, unit []*Todo) []*Todo {
		if seen[t.ID] {
			return unit
		}
		seen[t.ID] = true
		unit = append(unit, t)
		kids := children[t.ID]
		sort.SliceStable(kids, func(i, j int) bool { return kids[i].CreateAt < kids[j].CreateAt })
		for _, k := range kids {
			unit = walk(k, unit)
		}
		return unit
	}
	var units [][]*Todo
	for _, r := range roots {
		units = append(units, walk(r, nil))
	}
	// A cycle (only in corrupted data) has no root: its first todo starts a unit, so every
	// active todo is in exactly one unit.
	for _, t := range c.Todos {
		if active[t.ID] && !seen[t.ID] {
			units = append(units, walk(t, nil))
		}
	}
	from, to := p.bounds(len(units))
	for _, unit := range units[from:to] {
		todos = append(todos, unit...)
	}
	return todos, len(units)
}

// ClosedPage returns a page of the closed todos, most recently closed first; total is their
// number.
func (c *ChannelTodos) ClosedPage(p page) (todos []*Todo, total int) {
	var closed []*Todo
	for _, t := range c.Todos {
		if !t.IsOpen() {
			closed = append(closed, t)
		}
	}
	sort.SliceStable(closed, func(i, j int) bool { return closed[i].CompletedAt > closed[j].CompletedAt })
	from, to := p.bounds(len(closed))
	return closed[from:to], len(closed)
}

func validateMessage(message string) (string, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return "", badRequest("message must not be empty")
	}
	if utf8.RuneCountInString(message) > MaxMessageLength {
		return "", badRequest("message is too long")
	}
	return message, nil
}

func validateDescription(description string) (string, error) {
	return validateOptionalText("description", description, MaxDescriptionLength)
}

func validateResult(result string) (string, error) {
	return validateOptionalText("result", result, MaxResultLength)
}

func validateExternalRef(ref string) (string, error) {
	return validateOptionalText("external_ref", ref, MaxExternalRefLength)
}

func validateOptionalText(field, text string, maxLength int) (string, error) {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > maxLength {
		return "", badRequest(field + " is too long")
	}
	return text, nil
}

// validateStatus checks a requested status and its reason, and returns the reason to store.
func validateStatus(status, reason string) (string, error) {
	if !validStatus(status) {
		return "", badRequest(`unknown status; use "open", "in_progress", "blocked", "done" or "cancelled"`)
	}
	reason = strings.TrimSpace(reason)
	if status != StatusBlocked {
		if reason != "" {
			return "", badRequest(`"blocked_reason" is only for the status "blocked"`)
		}
		return "", nil
	}
	if reason == "" {
		return "", badRequest(`a blocked todo needs a "blocked_reason"`)
	}
	if utf8.RuneCountInString(reason) > MaxBlockedReasonLength {
		return "", badRequest("blocked_reason is too long")
	}
	return reason, nil
}

// checkParent verifies that todoID (or a new todo, if todoID is "") may become a subtask of parentID.
func (c *ChannelTodos) checkParent(todoID, parentID string) error {
	if parentID == "" {
		return nil
	}
	if parent, _ := c.Find(parentID); parent == nil {
		return badRequest("the parent todo does not exist in this channel")
	}
	height := 1
	if todoID != "" {
		if c.IsAncestorOrSelf(todoID, parentID) {
			return badRequest("a todo cannot be a subtask of itself or of its own subtask")
		}
		height = c.SubtreeHeight(todoID)
	}
	if c.Level(parentID)+height > MaxTreeDepth {
		return badRequest("subtasks are nested too deeply")
	}
	return nil
}
