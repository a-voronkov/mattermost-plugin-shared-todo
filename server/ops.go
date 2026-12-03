package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

// Operation kinds of a batch.
const (
	opCreate    = "create"
	opUpdate    = "update"
	opSetStatus = "set_status"
	opAssign    = "assign"
	opSetParent = "set_parent"
	opDelete    = "delete"

	// maxBatchOperations bounds the operations of one batch.
	maxBatchOperations = 200
	// maxRefLength bounds a batch-local reference.
	maxRefLength = 64
)

// Operation is one change of a batch. Which fields apply depends on Op; see allowedFields.
// Pointer fields distinguish "absent" from "set to the zero value".
type Operation struct {
	Op string `json:"op"`

	// Ref names a todo created by this operation, for later operations of the same batch.
	Ref string `json:"ref,omitempty"`
	// TodoID or TodoRef is the todo an operation other than create changes.
	TodoID  string `json:"todo_id,omitempty"`
	TodoRef string `json:"todo_ref,omitempty"`
	// ExpectedRevision, if set, must be the todo's revision before the batch.
	ExpectedRevision *int64 `json:"expected_revision,omitempty"`

	ParentID  *string `json:"parent_id,omitempty"`
	ParentRef string  `json:"parent_ref,omitempty"`

	Message       *string `json:"message,omitempty"`
	Description   *string `json:"description,omitempty"`
	AssigneeID    *string `json:"assignee_id,omitempty"`
	AutoComplete  *bool   `json:"auto_complete,omitempty"`
	Status        string  `json:"status,omitempty"`
	BlockedReason string  `json:"blocked_reason,omitempty"`
	Result        *string `json:"result,omitempty"`
	ExternalRef   *string `json:"external_ref,omitempty"`
	PostID        string  `json:"post_id,omitempty"`
	ReplyToThread bool    `json:"reply_to_thread,omitempty"`
	// CreatorID names the user a bot creates the todo for; see checkOnBehalf.
	CreatorID string `json:"creator_id,omitempty"`

	// present names the fields the operation's JSON had (see UnmarshalJSON); nil for an
	// operation built in code.
	present map[string]bool
}

func fieldSet(names ...string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	return set
}

// allowedFields lists, per operation, the fields it accepts. A field of another operation is
// an error rather than silently ignored: a caller who sends "status" with "update" expects it
// to be applied.
var allowedFields = map[string]map[string]bool{
	opCreate: fieldSet("ref", "parent_id", "parent_ref", "message", "description", "assignee_id",
		"auto_complete", "status", "blocked_reason", "result", "external_ref", "post_id", "reply_to_thread", "creator_id"),
	opUpdate:    fieldSet("todo_id", "todo_ref", "expected_revision", "message", "description", "auto_complete", "result", "external_ref"),
	opSetStatus: fieldSet("todo_id", "todo_ref", "expected_revision", "status", "blocked_reason"),
	opAssign:    fieldSet("todo_id", "todo_ref", "expected_revision", "assignee_id"),
	opSetParent: fieldSet("todo_id", "todo_ref", "expected_revision", "parent_id", "parent_ref"),
	opDelete:    fieldSet("todo_id", "todo_ref", "expected_revision"),
}

// UnmarshalJSON decodes an operation and remembers which fields the JSON had, so that a field
// sent with its zero value ("status": "") is still checked against allowedFields. Unknown
// fields are refused here too: a custom decoder does not inherit the caller's setting.
func (op *Operation) UnmarshalJSON(data []byte) error {
	type plain Operation
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode((*plain)(op)); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	op.present = make(map[string]bool, len(fields))
	for name := range fields {
		if name != "op" {
			op.present[name] = true
		}
	}
	return nil
}

// setFields returns the names of the fields the operation carries: those its JSON had, or,
// for an operation built in code, those that are not zero.
func (op *Operation) setFields() []string {
	if op.present != nil {
		names := make([]string, 0, len(op.present))
		for name := range op.present {
			names = append(names, name)
		}
		sort.Strings(names)
		return names
	}
	var names []string
	add := func(name string, set bool) {
		if set {
			names = append(names, name)
		}
	}
	add("ref", op.Ref != "")
	add("todo_id", op.TodoID != "")
	add("todo_ref", op.TodoRef != "")
	add("expected_revision", op.ExpectedRevision != nil)
	add("parent_id", op.ParentID != nil)
	add("parent_ref", op.ParentRef != "")
	add("message", op.Message != nil)
	add("description", op.Description != nil)
	add("assignee_id", op.AssigneeID != nil)
	add("auto_complete", op.AutoComplete != nil)
	add("status", op.Status != "")
	add("blocked_reason", op.BlockedReason != "")
	add("result", op.Result != nil)
	add("external_ref", op.ExternalRef != nil)
	add("post_id", op.PostID != "")
	add("reply_to_thread", op.ReplyToThread)
	add("creator_id", op.CreatorID != "")
	return names
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// preparedOp is an operation validated against everything outside the channel's list, with
// its texts normalized.
type preparedOp struct {
	*Operation
	index int

	// onlyIfClosed makes set_status a no-op on an active todo (the reopen endpoint).
	onlyIfClosed bool

	newID         string // create: the new todo's id, fixed across store retries
	status        string // create, set_status: the status to set
	message       string
	description   string
	result        string
	externalRef   string
	blockedReason string
	post          *model.Post
	permalink     string
	creatorID     string // create: the todo's creator when a bot creates it for someone, else ""

	// create of a series instance: the series, the occurrence (ms), and the creator and bot
	// copied from the series, whoever the actor is (the plugin's bot for a scheduled occurrence).
	seriesID     string
	occurrenceAt int64
	createdVia   string
}

// prepare validates a batch against everything that does not depend on the channel's list,
// which is checked when the batch is applied. Errors name the failing operation.
func (s *Service) prepare(actorID string, channel *model.Channel, ops []Operation) ([]*preparedOp, error) {
	if len(ops) == 0 {
		return nil, badRequest("the batch has no operations")
	}
	if len(ops) > maxBatchOperations {
		return nil, badRequest(fmt.Sprintf("a batch may have at most %d operations", maxBatchOperations))
	}
	refs := map[string]bool{}
	cached := func(check func(string) error) func(string) error {
		checked := map[string]error{}
		return func(id string) error {
			if err, ok := checked[id]; ok {
				return err
			}
			err := check(id)
			checked[id] = err
			return err
		}
	}
	checks := opChecks{
		assignee: cached(func(id string) error { return s.checkAssignee(channel, id) }),
		creator:  cached(func(id string) error { return s.checkOnBehalf(actorID, channel, id) }),
	}

	prepared := make([]*preparedOp, len(ops))
	for i := range ops {
		p, err := s.prepareOp(channel, &ops[i], refs, checks)
		if err != nil {
			return nil, atOperation(i, err)
		}
		p.index = i
		prepared[i] = p
		if p.Op == opCreate && p.Ref != "" {
			refs[p.Ref] = true
		}
	}
	return prepared, nil
}

// opChecks are the lookups prepareOp needs, cached across the operations of a batch.
type opChecks struct {
	assignee func(id string) error
	// creator checks a creator_id other than the actor's own.
	creator func(id string) error
}

func (s *Service) prepareOp(channel *model.Channel, op *Operation, refs map[string]bool, checks opChecks) (*preparedOp, error) {
	allowed, known := allowedFields[op.Op]
	if !known {
		return nil, badRequest(fmt.Sprintf("unknown operation %q; use create, update, set_status, assign, set_parent or delete", op.Op))
	}
	for _, name := range op.setFields() {
		if !allowed[name] {
			return nil, badRequest(fmt.Sprintf("%q is not a field of the %s operation", name, op.Op))
		}
	}

	p := &preparedOp{Operation: op}
	var err error
	if op.Message != nil || op.Op == opCreate {
		if p.message, err = validateMessage(deref(op.Message)); err != nil {
			return nil, err
		}
	}
	if p.description, err = validateDescription(deref(op.Description)); err != nil {
		return nil, err
	}
	if p.result, err = validateResult(deref(op.Result)); err != nil {
		return nil, err
	}
	if p.externalRef, err = validateExternalRef(deref(op.ExternalRef)); err != nil {
		return nil, err
	}
	if op.AssigneeID != nil && *op.AssigneeID != "" {
		if err = checks.assignee(*op.AssigneeID); err != nil {
			return nil, err
		}
	}
	if err = checkParentFields(op, refs); err != nil {
		return nil, err
	}

	if op.Op == opCreate {
		if op.Ref != "" && (len(op.Ref) > maxRefLength || refs[op.Ref]) {
			return nil, badRequest(fmt.Sprintf(`"ref" must be unique within the batch and at most %d characters`, maxRefLength))
		}
		p.newID = s.newID()
		p.status = op.Status
		if p.status == "" {
			p.status = StatusOpen
		}
		if p.blockedReason, err = validateStatus(p.status, op.BlockedReason); err != nil {
			return nil, err
		}
		if op.CreatorID != "" {
			if err = checks.creator(op.CreatorID); err != nil {
				return nil, err
			}
			p.creatorID = op.CreatorID
		}
		if op.PostID != "" {
			post, appErr := s.api.GetPost(op.PostID)
			if appErr != nil {
				return nil, lookupFailed(appErr, badRequest("the post must belong to this channel"), "the post")
			}
			if post.ChannelId != channel.Id || post.DeleteAt != 0 {
				return nil, badRequest("the post must belong to this channel")
			}
			p.post = post
			p.permalink = s.notifier.permalink(post.Id)
		}
		return p, nil
	}

	// Every other operation changes one todo.
	switch {
	case (op.TodoID == "") == (op.TodoRef == ""):
		return nil, badRequest(`give either "todo_id" or "todo_ref"`)
	case op.TodoRef != "" && !refs[op.TodoRef]:
		return nil, badRequest(`"todo_ref" must name a todo created by an earlier operation of the batch`)
	case op.TodoRef != "" && op.ExpectedRevision != nil:
		return nil, badRequest(`"expected_revision" is for todos that existed before the batch`)
	case op.TodoID != "" && !model.IsValidId(op.TodoID):
		return nil, notFound("todo not found")
	}
	switch op.Op {
	case opSetStatus:
		if op.Status == "" {
			return nil, badRequest(`"status" is required`)
		}
		p.status = op.Status
		if p.blockedReason, err = validateStatus(op.Status, op.BlockedReason); err != nil {
			return nil, err
		}
	case opAssign:
		if op.AssigneeID == nil {
			return nil, badRequest(`"assignee_id" is required ("" to unassign)`)
		}
	case opSetParent:
		if op.ParentID == nil && op.ParentRef == "" {
			return nil, badRequest(`"parent_id" is required ("" for a top-level todo)`)
		}
	}
	return p, nil
}

// checkParentFields validates parent_id / parent_ref of create and set_parent.
func checkParentFields(op *Operation, refs map[string]bool) error {
	parentID := deref(op.ParentID)
	switch {
	case parentID != "" && op.ParentRef != "":
		return badRequest(`give either "parent_id" or "parent_ref", not both`)
	case op.ParentRef != "" && !refs[op.ParentRef]:
		return badRequest(`"parent_ref" must name a todo created by an earlier operation of the batch`)
	case parentID != "" && !model.IsValidId(parentID):
		return badRequest("the parent todo does not exist in this channel")
	}
	return nil
}

// change is the outcome of one stored update of a channel's list.
type change struct {
	// unchanged: every operation asked for the state the todos already had; nothing was stored.
	unchanged bool
	channelID string
	list      *ChannelTodos
	before    map[string]*Todo  // every todo of the list before the update
	refs      map[string]string // batch ref -> id of the todo it created
	// targets are the todos pruning must keep: named or created by an operation, or moved up
	// by one (the subtasks of a deleted todo).
	targets map[string]bool
	// asked are the todos an operation itself changed; others changed automatically (a parent
	// closed by its subtasks, a subtask moved up), which history records as auto.
	asked   map[string]bool
	created []string // ids of the created todos, in operation order
	// nextCreateAt is the CreateAt of the next created todo. A batch's todos get consecutive
	// times ending at now, so siblings keep the batch's order, but never one at or before a
	// stored todo's (only then, for batches milliseconds apart, a little ahead of now).
	nextCreateAt int64
	deleted      []*Todo // explicitly deleted todos (that existed before), as they were
	pruned       []*Todo // closed todos removed to respect the configured maximum
	now          int64

	// seriesBefore is every series of the list before the update; changedSeries and
	// deletedSeries are filled by bumpSeries from the difference.
	seriesBefore  map[string]*Series
	changedSeries []string // created or changed series, bookkeeping included
	deletedSeries []string

	// bookkeeping is set by a hook whose write only records what became of a series'
	// occurrence (a skip): like updateChannelBookkeeping, it may grow the list past its size
	// limit by those few bytes, since a refused skip would be refused again every minute.
	bookkeeping bool
}

// applyHook is an extra change of a write, run inside its compare-and-set loop after the
// operations: series writes and the scheduler use it to change list.Series and to create
// instances (ch.create) in the same atomic write. It may run more than once and must not have
// side effects outside ch. errUnchanged stores nothing.
type applyHook func(ch *change) error

// seriesChanged reports whether the write changed the channel's series.
func (ch *change) seriesChanged() bool {
	return len(ch.changedSeries) > 0 || len(ch.deletedSeries) > 0
}

// todosChanged reports whether the write changed any todo.
func (ch *change) todosChanged() bool {
	return len(ch.created) > 0 || len(ch.deleted) > 0 || len(ch.pruned) > 0 || len(ch.modified()) > 0
}

func (ch *change) isCreated(id string) bool {
	for _, c := range ch.created {
		if c == id {
			return true
		}
	}
	return false
}

// modified returns the todos that existed before and were changed, in their new state.
func (ch *change) modified() []*Todo {
	var out []*Todo
	for _, t := range ch.list.Todos {
		if b, ok := ch.before[t.ID]; ok && b.Revision != t.Revision {
			out = append(out, t)
		}
	}
	return out
}

// errUnchanged is returned by an update function to say there is nothing to store.
var errUnchanged = errors.New("unchanged")

// apply runs the prepared operations on the channel's list in one atomic store update. Either
// every operation is applied or, on the first error, none. After the operations, closed todos
// beyond the configured number are pruned (never one the batch touched), and every changed todo
// gets its next revision. hook, if not nil, runs after the operations, in the same write.
func (s *Service) apply(actorID string, channel *model.Channel, ops []*preparedOp, hook applyHook) (*change, error) {
	maxDone := s.config().maxDoneTodos()
	moderator := false
	for _, op := range ops {
		if op.Op == opDelete {
			moderator = s.isModerator(actorID, channel)
			break
		}
	}

	creates := int64(0)
	for _, op := range ops {
		if op.Op == opCreate {
			creates++
		}
	}

	ch := &change{}
	attempt := func(list *ChannelTodos) error {
		// Time never goes back within a channel: a batch may have created todos a few
		// milliseconds ahead of the clock (see nextCreateAt), and a change after it must not
		// get an earlier time, or history would list it before the creation.
		now := s.now()
		for _, t := range list.Todos {
			now = max(now, t.CreateAt, t.UpdateAt)
		}
		*ch = change{
			channelID:    channel.Id,
			list:         list,
			before:       make(map[string]*Todo, len(list.Todos)),
			refs:         map[string]string{},
			targets:      map[string]bool{},
			asked:        map[string]bool{},
			now:          now,
			nextCreateAt: now - creates + 1,
			seriesBefore: make(map[string]*Series, len(list.Series)),
		}
		for _, t := range list.Todos {
			ch.before[t.ID] = t.Clone()
			// Never before a stored todo: a sibling created a moment ago stays first.
			if t.CreateAt >= ch.nextCreateAt {
				ch.nextCreateAt = t.CreateAt + 1
			}
		}
		for _, sr := range list.Series {
			ch.seriesBefore[sr.ID] = sr.Clone()
		}
		openBefore, _ := list.Counts()
		for _, op := range ops {
			if err := ch.applyOp(op, actorID, moderator); err != nil {
				return atOperation(op.index, err)
			}
		}
		if hook != nil {
			if err := hook(ch); err != nil {
				return err
			}
		}
		if open, _ := list.Counts(); open > MaxOpenTodosPerChannel && open > openBefore {
			return conflict("this channel already has too many open todos")
		}
		ch.pruned = list.PruneDone(maxDone, ch.targets)
		todos := ch.bumpRevisions(actorID)
		if series := ch.bumpSeries(actorID); !todos && !series {
			return errUnchanged
		}
		return nil
	}
	_, err := s.store.updateChannelTodos(channel.Id, func(list *ChannelTodos) (bool, error) {
		err := attempt(list)
		return !ch.bookkeeping, err
	})
	if errors.Is(err, errUnchanged) {
		ch.unchanged, err = true, nil
	}
	if err != nil {
		if ae, ok := asAPIError(err); ok && ae.todo != nil {
			ae.View = s.storedView(actorID, channel, ae.todo.ID)
		}
		return nil, err
	}
	return ch, nil
}

// storedView renders the todo as it is stored now, for an error about it: not as the failed
// batch had changed it, since none of that was kept. Nil if it is not stored (any more).
func (s *Service) storedView(userID string, channel *model.Channel, todoID string) *TodoView {
	list, err := s.store.GetChannelTodos(channel.Id)
	if err != nil {
		s.api.LogWarn("Failed to load the todo an error is about", "todo_id", todoID, "err", err.Error())
		return nil
	}
	todo, _ := list.Find(todoID)
	if todo == nil {
		return nil
	}
	return s.newViewer(userID, channel, list).view(todo)
}

// externalRefTaken is the error for an external_ref that other already has. If other got it
// from this batch (created with it, or given it by an earlier operation), the batch itself is
// contradictory; otherwise it is the stored todo the caller should adopt.
func (ch *change) externalRefTaken(other *Todo) error {
	if b := ch.before[other.ID]; b == nil || b.ExternalRef != other.ExternalRef {
		return badRequest("two todos of this batch have the same external_ref")
	}
	return conflictAbout(codeExternalRefExists, "a todo of this channel already has this external_ref", other)
}

// applyOp applies one operation to ch.list.
func (ch *change) applyOp(op *preparedOp, actorID string, moderator bool) error {
	list := ch.list
	if op.Op == opCreate {
		return ch.create(op, actorID)
	}

	id := op.TodoID
	if op.TodoRef != "" {
		id = ch.refs[op.TodoRef]
	}
	todo, index := list.Find(id)
	if todo == nil {
		return notFound("todo not found")
	}
	ch.targets[id] = true
	prev := todo.Clone()
	defer func() {
		if !sameContent(prev, todo) {
			ch.asked[id] = true
		}
	}()
	if op.ExpectedRevision != nil {
		if b := ch.before[id]; b != nil && b.Revision != *op.ExpectedRevision {
			return conflictAbout(codeRevisionMismatch, "the todo was changed meanwhile", b)
		}
	}

	switch op.Op {
	case opUpdate:
		if op.Message != nil {
			todo.Message = op.message
		}
		if op.Description != nil {
			todo.Description = op.description
		}
		if op.Result != nil {
			todo.Result = op.result
		}
		if op.ExternalRef != nil && op.externalRef != todo.ExternalRef {
			if other := list.FindByExternalRef(op.externalRef); other != nil {
				return ch.externalRefTaken(other)
			}
			todo.ExternalRef = op.externalRef
		}
		if op.AutoComplete != nil && *op.AutoComplete != todo.AutoComplete {
			todo.AutoComplete = *op.AutoComplete
			if !todo.AutoComplete {
				// From now on the status is the people's call: keep it, but never reopen it automatically.
				todo.AutoCompleted = false
			}
			list.Reconcile(todo.ID, true, ch.now, actorID)
		}
	case opSetStatus:
		if (op.onlyIfClosed && todo.IsOpen()) || (todo.Status == op.status && todo.BlockedReason == op.blockedReason) {
			return nil
		}
		todo.setStatus(op.status, op.blockedReason, ch.now, actorID, false)
		list.Reconcile(todo.ID, false, ch.now, actorID)
	case opAssign:
		todo.AssigneeID = *op.AssigneeID
	case opSetParent:
		parentID := deref(op.ParentID)
		if op.ParentRef != "" {
			parentID = ch.refs[op.ParentRef]
		}
		if todo.ParentID == parentID {
			return nil
		}
		if err := list.checkParent(todo.ID, parentID); err != nil {
			return err
		}
		oldParentID := todo.ParentID
		todo.ParentID = parentID
		list.Reconcile(oldParentID, true, ch.now, actorID)
		list.Reconcile(todo.ID, false, ch.now, actorID)
	case opDelete:
		if !moderator && !todo.createdBy(actorID) {
			return forbidden("only the creator of a todo, the bot that created it for them, or a channel admin can delete it")
		}
		if ch.isCreated(id) {
			// Created and deleted by the same batch: as if it never existed.
			kept := ch.created[:0]
			for _, c := range ch.created {
				if c != id {
					kept = append(kept, c)
				}
			}
			// Its ref keeps pointing at the deleted id, so a later operation naming it fails
			// as "not found" instead of reading as "no parent".
			ch.created = kept
		} else {
			ch.deleted = append(ch.deleted, ch.before[id])
		}
		// Its subtasks move up to its parent: the batch moved them, so pruning keeps them.
		for _, t := range list.Todos {
			if t.ParentID == id {
				ch.targets[t.ID] = true
			}
		}
		parentID := todo.ParentID
		list.Remove(index)
		list.Reconcile(parentID, true, ch.now, actorID)
	}
	return nil
}

func (ch *change) create(op *preparedOp, actorID string) error {
	list := ch.list
	parentID := deref(op.ParentID)
	if op.ParentRef != "" {
		parentID = ch.refs[op.ParentRef]
	}
	if err := list.checkParent("", parentID); err != nil {
		return err
	}
	if other := list.FindByExternalRef(op.externalRef); other != nil {
		return ch.externalRefTaken(other)
	}

	todo := &Todo{
		ID:          op.newID,
		ChannelID:   ch.channelID,
		ParentID:    parentID,
		Message:     op.message,
		Description: op.description,
		Result:      op.result,
		ExternalRef: op.externalRef,
		CreatorID:   actorID,
		AssigneeID:  deref(op.AssigneeID),
		Status:      StatusOpen,
		CreateAt:    ch.nextCreateAt,
	}
	switch {
	case op.seriesID != "":
		// An instance is the series' todo, whoever triggered it: its creator (and the bot that
		// created the series for them) may delete it, as they may delete the series.
		todo.CreatorID, todo.CreatedVia = op.creatorID, op.createdVia
		todo.SeriesID, todo.OccurrenceAt = op.seriesID, op.occurrenceAt
	case op.creatorID != "" && op.creatorID != actorID:
		todo.CreatorID, todo.CreatedVia = op.creatorID, actorID
	}
	ch.nextCreateAt++
	if op.AutoComplete != nil {
		todo.AutoComplete = *op.AutoComplete
	}
	if op.post != nil {
		todo.PostID = op.post.Id
		todo.PostPermalink = op.permalink
		todo.ReplyToThread = op.ReplyToThread
	}
	todo.setStatus(op.status, op.blockedReason, ch.now, actorID, false)

	list.Todos = append([]*Todo{todo}, list.Todos...)
	if op.Ref != "" {
		ch.refs[op.Ref] = todo.ID
	}
	ch.created = append(ch.created, todo.ID)
	ch.targets[todo.ID] = true
	ch.asked[todo.ID] = true
	list.Reconcile(todo.ID, false, ch.now, actorID)
	return nil
}

// bumpRevisions gives every created todo revision 1 and every changed one its next revision,
// and reports whether anything changed at all.
func (ch *change) bumpRevisions(actorID string) bool {
	changed := len(ch.deleted) > 0
	for _, t := range ch.list.Todos {
		if ch.isCreated(t.ID) {
			t.Revision, t.UpdateAt, t.UpdatedBy = 1, t.CreateAt, actorID
			changed = true
			continue
		}
		if b := ch.before[t.ID]; b != nil && !sameContent(b, t) {
			t.Revision, t.UpdateAt, t.UpdatedBy = b.Revision+1, ch.now, actorID
			changed = true
		}
	}
	return changed
}

// BatchResponse is the outcome of a batch as returned to the caller.
type BatchResponse struct {
	ChannelID string            `json:"channel_id"`
	Revision  int64             `json:"revision"`
	Refs      map[string]string `json:"refs"`
	// Todos are the todos the batch created or changed, automatic changes included.
	Todos []*TodoView `json:"todos"`
	// DeletedIDs are the todos the batch deleted, and closed todos pruned meanwhile.
	DeletedIDs []string `json:"deleted_ids"`
}

// Batch applies the operations to the channel's list atomically and runs their side effects.
func (s *Service) Batch(userID, channelID string, ops []Operation) (*BatchResponse, error) {
	channel, ch, err := s.run(userID, channelID, ops)
	if err != nil {
		return nil, err
	}
	v := s.newViewer(userID, channel, ch.list)
	resp := &BatchResponse{
		ChannelID:  channelID,
		Revision:   ch.list.Rev,
		Refs:       map[string]string{},
		Todos:      []*TodoView{},
		DeletedIDs: []string{},
	}
	for ref, id := range ch.refs {
		// A todo the batch created and deleted again has no id to report.
		if ch.isCreated(id) {
			resp.Refs[ref] = id
		}
	}
	if ch.unchanged {
		return resp, nil
	}
	for _, id := range ch.created {
		if t, _ := ch.list.Find(id); t != nil {
			resp.Todos = append(resp.Todos, v.view(t.Clone()))
		}
	}
	for _, t := range ch.modified() {
		resp.Todos = append(resp.Todos, v.view(t.Clone()))
	}
	for _, t := range append(append([]*Todo{}, ch.deleted...), ch.pruned...) {
		resp.DeletedIDs = append(resp.DeletedIDs, t.ID)
	}
	return resp, nil
}

// run checks the user may change the channel, prepares and applies the operations, and runs
// their side effects.
func (s *Service) run(userID, channelID string, ops []Operation) (*model.Channel, *change, error) {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return nil, nil, err
	}
	prepared, err := s.prepare(userID, channel, ops)
	if err != nil {
		return nil, nil, err
	}
	return s.runPrepared(userID, channel, prepared)
}

func (s *Service) runPrepared(userID string, channel *model.Channel, prepared []*preparedOp) (*model.Channel, *change, error) {
	ch, err := s.apply(userID, channel, prepared, nil)
	if err != nil {
		return nil, nil, err
	}
	s.afterApply(userID, channel, ch)
	return channel, ch, nil
}

// single runs one operation for the single-todo endpoints and returns the todo it is about,
// as the user sees it. An error does not name the operation: there is only one.
func (s *Service) single(userID, channelID string, op Operation, onlyIfClosed bool) (*TodoView, error) {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	prepared, err := s.prepare(userID, channel, []Operation{op})
	if err != nil {
		return nil, withoutOperation(err)
	}
	prepared[0].onlyIfClosed = onlyIfClosed
	_, ch, err := s.runPrepared(userID, channel, prepared)
	if err != nil {
		return nil, withoutOperation(err)
	}
	id := op.TodoID
	if op.Op == opCreate {
		id = prepared[0].newID
	}
	todo, _ := ch.list.Find(id)
	if todo == nil {
		return nil, nil
	}
	return s.newViewer(userID, channel, ch.list).view(todo.Clone()), nil
}

func withoutOperation(err error) error {
	if ae, ok := asAPIError(err); ok && ae.Operation >= 0 {
		c := *ae
		c.Operation = -1
		return &c
	}
	return err
}

// Tree returns the todo and all its descendants, every status, depth-first.
func (s *Service) Tree(userID, channelID, todoID string) (*ListResponse, error) {
	channel, err := s.readableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	list, err := s.store.GetChannelTodos(channelID)
	if err != nil {
		return nil, err
	}
	todos := list.Subtree(todoID)
	if len(todos) == 0 {
		return nil, notFound("todo not found")
	}
	return s.listResponse(userID, channel, list, todos), nil
}

// Find returns the channel's todos with the given external reference or post, every status.
func (s *Service) Find(userID, channelID, externalRef, postID string) (*ListResponse, error) {
	channel, err := s.readableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	list, err := s.store.GetChannelTodos(channelID)
	if err != nil {
		return nil, err
	}
	externalRef = strings.TrimSpace(externalRef)
	if externalRef == "" && postID == "" {
		// An empty filter would match every todo: a lookup that finds "one" is a bug for the caller.
		return nil, badRequest(`give a non-empty "external_ref" or "post_id"`)
	}
	var found []*Todo
	for _, t := range list.Ordered(true) {
		if (externalRef == "" || t.ExternalRef == externalRef) && (postID == "" || t.PostID == postID) {
			found = append(found, t)
		}
	}
	return s.listResponse(userID, channel, list, found), nil
}

// History returns the todo's history, newest first. It stays readable for a while after the
// todo was deleted.
func (s *Service) History(userID, channelID, todoID string) ([]HistoryEntry, error) {
	if _, err := s.readableChannel(userID, channelID); err != nil {
		return nil, err
	}
	if !model.IsValidId(todoID) {
		return nil, notFound("todo not found")
	}
	historyChannel, entries, err := s.store.GetHistory(todoID)
	if err != nil {
		return nil, err
	}
	if historyChannel != "" && historyChannel != channelID {
		return nil, notFound("todo not found")
	}
	if historyChannel == "" {
		// No history (yet): only an existing todo of this channel has an empty one.
		list, lerr := s.store.GetChannelTodos(channelID)
		if lerr != nil {
			return nil, lerr
		}
		if t, _ := list.Find(todoID); t == nil {
			return nil, notFound("todo not found")
		}
	}
	return entries, nil
}

func (s *Service) listResponse(userID string, channel *model.Channel, list *ChannelTodos, todos []*Todo) *ListResponse {
	v := s.newViewer(userID, channel, list)
	resp := &ListResponse{ChannelID: channel.Id, Revision: list.Rev, Todos: []*TodoView{}, CanWrite: v.writer, SeriesCount: len(list.Series)}
	resp.OpenCount, resp.DoneCount = list.Counts()
	for _, t := range todos {
		resp.Todos = append(resp.Todos, v.view(t))
	}
	return resp
}
