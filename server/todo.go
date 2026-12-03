package main

import (
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	// StatusOpen marks a todo that still has to be done.
	StatusOpen = "open"
	// StatusDone marks a completed todo.
	StatusDone = "done"

	// MaxMessageLength is the maximum length, in characters, of a todo's message.
	MaxMessageLength = 4000
	// MaxDescriptionLength is the maximum length, in characters, of a todo's description.
	MaxDescriptionLength = 16000
	// MaxOpenTodosPerChannel bounds the open todos one channel can hold.
	MaxOpenTodosPerChannel = 1000
	// MaxTreeDepth bounds how many levels a tree of subtasks may have (a root todo is level 1).
	MaxTreeDepth = 10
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
	AssigneeID    string `json:"assignee_id,omitempty"`
	Status        string `json:"status"`
	// AutoComplete: the todo completes itself when all its subtasks are done.
	AutoComplete bool `json:"auto_complete,omitempty"`
	// AutoCompleted: the todo was completed by AutoComplete, not by a person, so it reopens
	// when one of its subtasks is reopened or an open subtask is added.
	AutoCompleted bool   `json:"auto_completed,omitempty"`
	CreateAt      int64  `json:"create_at"`
	UpdateAt      int64  `json:"update_at"`
	CompletedAt   int64  `json:"completed_at,omitempty"`
	CompletedBy   string `json:"completed_by,omitempty"`
}

// IsOpen reports whether the todo still has to be done.
func (t *Todo) IsOpen() bool {
	return t.Status != StatusDone
}

// Clone returns a copy of the todo.
func (t *Todo) Clone() *Todo {
	c := *t
	return &c
}

func (t *Todo) markDone(now int64, by string, auto bool) {
	t.Status = StatusDone
	t.CompletedAt = now
	t.CompletedBy = by
	t.AutoCompleted = auto
	t.UpdateAt = now
}

func (t *Todo) markOpen(now int64) {
	t.Status = StatusOpen
	t.CompletedAt = 0
	t.CompletedBy = ""
	t.AutoCompleted = false
	t.UpdateAt = now
}

// ChannelTodos is the stored list of one channel.
type ChannelTodos struct {
	Todos []*Todo `json:"todos"`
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
func (c *ChannelTodos) SubtaskCounts() map[string][2]int {
	counts := map[string][2]int{}
	for _, t := range c.Todos {
		if t.ParentID == "" {
			continue
		}
		n := counts[t.ParentID]
		n[0]++
		if !t.IsOpen() {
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
// fromID (if includeSelf) or at its parent, walking up to the root:
//   - an open todo whose subtasks are all done becomes done (auto-completed by actor);
//   - an auto-completed todo with an open subtask becomes open again.
//
// Todos completed by a person are never reopened automatically.
func (c *ChannelTodos) Reconcile(fromID string, includeSelf bool, now int64, actor string) {
	var chain []*Todo
	if includeSelf {
		if t, _ := c.Find(fromID); t != nil {
			chain = append(chain, t)
		}
	}
	chain = append(chain, c.ancestors(fromID)...)

	for _, t := range chain {
		if !t.AutoComplete {
			continue
		}
		children := c.Children(t.ID)
		if len(children) == 0 {
			continue
		}
		allDone := true
		for _, child := range children {
			if child.IsOpen() {
				allDone = false
				break
			}
		}
		switch {
		case allDone && t.IsOpen():
			t.markDone(now, actor, true)
		case !allDone && !t.IsOpen() && t.AutoCompleted:
			t.markOpen(now)
		}
	}
}

// Counts returns the number of open and done todos.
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

// PruneDone keeps at most maxDone completed todos, removing the ones completed longest ago.
// Completed todos that are still part of a tree in use (they have subtasks, or their parent is
// open) are kept regardless, so a tree never loses pieces while someone works on it.
// keepID, if set, is never pruned: it is the todo the current request is about, whose side
// effects (notifications, thread replies) are still to be sent. It returns the removed todos.
func (c *ChannelTodos) PruneDone(maxDone int, keepID string) []*Todo {
	if maxDone < 0 {
		maxDone = 0
	}
	_, done := c.Counts()
	if done <= maxDone {
		return nil
	}

	counts := c.SubtaskCounts()
	var candidates []*Todo
	for _, t := range c.Todos {
		if t.IsOpen() || counts[t.ID][0] > 0 || (keepID != "" && t.ID == keepID) {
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

// Ordered returns the open todos in stored order (newest first), followed, when includeDone
// is set, by the done todos, most recently completed first.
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
	description = strings.TrimSpace(description)
	if utf8.RuneCountInString(description) > MaxDescriptionLength {
		return "", badRequest("description is too long")
	}
	return description, nil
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
