package main

import (
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/pkg/errors"
)

const (
	// MaxSeriesPerChannel bounds the recurring series of one channel.
	MaxSeriesPerChannel = 100
	// seriesNextShown is how many upcoming occurrences a SeriesView lists.
	seriesNextShown = 3
	// maxPreviewCount bounds the occurrences a schedule preview lists.
	maxPreviewCount = 10

	// Reasons an occurrence created no instance (Series.LastSkipReason).
	skipPreviousActive  = "previous_active"
	skipTooManyTodos    = "too_many_todos"
	skipChannelArchived = "channel_archived"
	skipError           = "error"

	// WSEventRecurringChanged tells the members of a channel that its series changed.
	WSEventRecurringChanged = "recurring_changed"
)

// Series is a recurring todo: a template and a schedule. When an occurrence comes, the
// scheduler creates a todo from the template (an instance) in the channel.
type Series struct {
	ID           string   `json:"id"`
	ChannelID    string   `json:"channel_id"`
	Message      string   `json:"message"`
	Description  string   `json:"description,omitempty"`
	AssigneeID   string   `json:"assignee_id,omitempty"`
	AutoComplete bool     `json:"auto_complete,omitempty"`
	Schedule     Schedule `json:"schedule"`
	Paused       bool     `json:"paused,omitempty"`
	CreatorID    string   `json:"creator_id"`
	// CreatedVia is the bot that created the series on behalf of CreatorID; "" otherwise.
	CreatedVia string `json:"created_via,omitempty"`
	CreateAt   int64  `json:"create_at"`
	UpdateAt   int64  `json:"update_at"`
	UpdatedBy  string `json:"updated_by,omitempty"`
	// Revision grows with every change of the fields above. The scheduler's bookkeeping below
	// does not count, so that a tick never breaks an edit's expected_revision.
	Revision int64 `json:"revision"`

	// NextAt (ms) is the next occurrence to handle; 0 when paused or when none is left.
	NextAt int64 `json:"next_at,omitempty"`
	// LastAt is the last occurrence handled, whether it created an instance or was skipped.
	LastAt int64 `json:"last_at,omitempty"`
	// LastTodoID is the last instance created (by the schedule or by "run").
	LastTodoID string `json:"last_todo_id,omitempty"`
	// LastSkippedAt is the last occurrence that created no instance, and LastSkipReason why.
	LastSkippedAt  int64  `json:"last_skipped_at,omitempty"`
	LastSkipReason string `json:"last_skip_reason,omitempty"`
}

// Clone returns a deep copy of the series.
func (sr *Series) Clone() *Series {
	c := *sr
	c.Schedule = sr.Schedule.clone()
	return &c
}

func (s Schedule) clone() Schedule {
	c := s
	c.Weekdays = append([]string(nil), s.Weekdays...)
	c.MonthDays = append([]int(nil), s.MonthDays...)
	c.Times = append([]string(nil), s.Times...)
	if s.MonthNth != nil {
		nth := *s.MonthNth
		c.MonthNth = &nth
	}
	return c
}

// createdBy reports whether the user created the series: as its creator, or as the bot that
// created it for them.
func (sr *Series) createdBy(userID string) bool {
	return userID != "" && (sr.CreatorID == userID || sr.CreatedVia == userID)
}

// seriesContent is the series without its change bookkeeping and the scheduler's: what a
// revision is about.
func seriesContent(sr *Series) Series {
	c := *sr.Clone()
	c.Revision, c.UpdateAt, c.UpdatedBy = 0, 0, ""
	c.NextAt, c.LastAt, c.LastTodoID, c.LastSkippedAt, c.LastSkipReason = 0, 0, "", 0, ""
	return c
}

// bumpSeries gives every created series revision 1 and every changed one its next revision,
// records which series changed or were deleted, and reports whether any did. A change of the
// scheduler's bookkeeping alone is a change to store, not a new revision.
func (ch *change) bumpSeries(actorID string) bool {
	ch.changedSeries, ch.deletedSeries = nil, nil
	present := make(map[string]bool, len(ch.list.Series))
	for _, sr := range ch.list.Series {
		present[sr.ID] = true
		before := ch.seriesBefore[sr.ID]
		switch {
		case before == nil:
			sr.Revision, sr.CreateAt, sr.UpdateAt, sr.UpdatedBy = 1, ch.now, ch.now, actorID
		case !reflect.DeepEqual(seriesContent(before), seriesContent(sr)):
			sr.Revision, sr.UpdateAt, sr.UpdatedBy = before.Revision+1, ch.now, actorID
		case reflect.DeepEqual(*before, *sr.Clone()): // both cloned: an empty list compares as nil
			continue
		}
		ch.changedSeries = append(ch.changedSeries, sr.ID)
	}
	for id := range ch.seriesBefore {
		if !present[id] {
			ch.deletedSeries = append(ch.deletedSeries, id)
		}
	}
	return ch.seriesChanged()
}

// conflictAboutSeries is a conflict with a code, about a stored series the caller should see.
func conflictAboutSeries(code, msg string, sr *Series) error {
	e := newAPIError(http.StatusConflict, msg)
	e.Code = code
	e.series = sr.Clone()
	return e
}

// SeriesView is a series as returned to one user.
type SeriesView struct {
	*Series
	CanDelete bool   `json:"can_delete"`
	RRule     string `json:"rrule"`
	// Summary is the schedule in words, in the user's language.
	Summary string `json:"summary"`
	// Next are the upcoming occurrences (ms), starting at NextAt; empty when paused or finished.
	Next []int64 `json:"next"`
	// ActiveInstanceID is the last instance, while it is still active.
	ActiveInstanceID string `json:"active_instance_id,omitempty"`
}

// SeriesListResponse is a channel's series as returned to one user.
type SeriesListResponse struct {
	ChannelID string        `json:"channel_id"`
	Series    []*SeriesView `json:"series"`
	CanWrite  bool          `json:"can_write"`
}

// PreviewResponse describes a schedule: normalized, as an RRULE, in words, and when it occurs.
type PreviewResponse struct {
	Schedule Schedule `json:"schedule"`
	RRule    string   `json:"rrule"`
	Summary  string   `json:"summary"`
	Next     []int64  `json:"next"`
}

// CreateSeriesRequest is the input of Service.CreateSeries.
type CreateSeriesRequest struct {
	Message      string   `json:"message"`
	Description  string   `json:"description"`
	AssigneeID   string   `json:"assignee_id"`
	AutoComplete bool     `json:"auto_complete"`
	Schedule     Schedule `json:"schedule"`
	Paused       bool     `json:"paused"`
	// CreatorID lets a bot create the series for a member of the channel (see checkOnBehalf).
	CreatorID string `json:"creator_id"`
}

// UpdateSeriesRequest is the input of Service.UpdateSeries; nil fields stay unchanged.
// Schedule replaces the whole schedule.
type UpdateSeriesRequest struct {
	Message          *string   `json:"message"`
	Description      *string   `json:"description"`
	AssigneeID       *string   `json:"assignee_id"`
	AutoComplete     *bool     `json:"auto_complete"`
	Schedule         *Schedule `json:"schedule"`
	ExpectedRevision *int64    `json:"expected_revision"`
}

// seriesViewer renders series for one user.
type seriesViewer struct {
	writer, moderator bool
	userID, locale    string
	list              *ChannelTodos
}

func (s *Service) newSeriesViewer(userID string, channel *model.Channel, list *ChannelTodos) *seriesViewer {
	writer := s.canWrite(userID, channel)
	return &seriesViewer{
		writer:    writer,
		moderator: writer && s.isModerator(userID, channel),
		userID:    userID,
		locale:    s.notifier.locale(userID),
		list:      list,
	}
}

func (v *seriesViewer) view(sr *Series) *SeriesView {
	sr = sr.Clone()
	view := &SeriesView{
		Series:    sr,
		CanDelete: v.writer && (v.moderator || sr.createdBy(v.userID)),
		RRule:     sr.Schedule.RRule(),
		Summary:   sr.Schedule.Summary(v.locale),
		Next:      []int64{},
	}
	if sr.NextAt > 0 && !sr.Paused {
		if rec, err := NewRecurrence(sr.Schedule); err == nil {
			for _, t := range rec.Upcoming(time.UnixMilli(sr.NextAt), seriesNextShown) {
				view.Next = append(view.Next, t.UnixMilli())
			}
		}
	}
	if t, _ := v.list.Find(sr.LastTodoID); t != nil && t.IsOpen() {
		view.ActiveInstanceID = t.ID
	}
	return view
}

// timezoneOf is the user's Mattermost time zone, "" if they have none. A failed lookup is an
// error: taking it for "none" would store the series in UTC, hours off for good.
func (s *Service) timezoneOf(userID string) (string, error) {
	user, appErr := s.api.GetUser(userID)
	if appErr != nil {
		if appErr.StatusCode == http.StatusNotFound {
			return "", nil
		}
		return "", errors.Wrap(appErr, "failed to load the user's time zone")
	}
	return user.GetPreferredTimezone(), nil
}

// defaultTimezone is the time zone a schedule without one takes: the user's. It looks the user
// up only when the schedule needs it.
func (s *Service) defaultTimezone(schedule Schedule, userID string) (string, error) {
	if schedule.Timezone != "" {
		return "", nil
	}
	return s.timezoneOf(userID)
}

// nextOccurrence is the first occurrence of the normalized schedule after now (ms), 0 if none.
func nextOccurrence(schedule Schedule, now int64) (int64, error) {
	rec, err := NewRecurrence(schedule)
	if err != nil {
		return 0, err
	}
	next, ok := rec.NextAfter(time.UnixMilli(now))
	if !ok {
		return 0, nil
	}
	return next.UnixMilli(), nil
}

// seriesWrite stores a change of the channel's series (and, for "run", an instance) and runs
// its side effects. lowerTo is the earliest next_at the change may give a series: the index is
// lowered to it first, so the scheduler cannot miss it even if this request dies midway.
func (s *Service) seriesWrite(userID string, channel *model.Channel, lowerTo int64, hook applyHook) (*change, error) {
	if err := s.store.LowerSeriesIndex(channel.Id, lowerTo); err != nil {
		return nil, err
	}
	ch, err := s.apply(userID, channel, nil, hook)
	if err != nil {
		if ae, ok := asAPIError(err); ok && ae.series != nil {
			ae.SeriesView = s.storedSeriesView(userID, channel, ae.series.ID)
		}
		return nil, err
	}
	s.afterApply(userID, channel, ch)
	return ch, nil
}

// afterSeriesChange brings the scheduler's index in line with the stored series and tells the
// channel's members. The change is stored: failures are logged, and the scheduler's hourly
// re-read repairs the index.
func (s *Service) afterSeriesChange(channel *model.Channel, ch *change) {
	if err := s.store.SetSeriesIndex(channel.Id, ch.list, s.now()); err != nil {
		s.api.LogError("Failed to update the series index", "channel_id", channel.Id, "err", err.Error())
	}
	s.api.PublishWebSocketEvent(WSEventRecurringChanged, map[string]any{
		"channel_id":       channel.Id,
		"channel_revision": ch.list.Rev,
		"series_ids":       strings.Join(ch.changedSeries, ","),
		"deleted_ids":      strings.Join(ch.deletedSeries, ","),
	}, &model.WebsocketBroadcast{ChannelId: channel.Id})
}

// storedSeriesView renders the series as stored now, for an error about it; nil if it is gone.
func (s *Service) storedSeriesView(userID string, channel *model.Channel, seriesID string) *SeriesView {
	list, err := s.store.GetChannelTodos(channel.Id)
	if err != nil {
		s.api.LogWarn("Failed to load the series an error is about", "series_id", seriesID, "err", err.Error())
		return nil
	}
	sr, _ := list.FindSeries(seriesID)
	if sr == nil {
		return nil
	}
	return s.newSeriesViewer(userID, channel, list).view(sr)
}

// changedSeriesView renders the series as the write left it.
func (s *Service) changedSeriesView(userID string, channel *model.Channel, ch *change, seriesID string) (*SeriesView, error) {
	sr, _ := ch.list.FindSeries(seriesID)
	if sr == nil {
		return nil, notFound("recurring todo not found")
	}
	return s.newSeriesViewer(userID, channel, ch.list).view(sr), nil
}

// findSeries returns the series of the hook's list, or the error for a missing one, and checks
// the caller's expected revision.
func findSeries(ch *change, seriesID string, expected *int64) (*Series, error) {
	sr, _ := ch.list.FindSeries(seriesID)
	if sr == nil {
		return nil, notFound("recurring todo not found")
	}
	if expected != nil && sr.Revision != *expected {
		return nil, conflictAboutSeries(codeRevisionMismatch, "the recurring todo was changed meanwhile", sr)
	}
	return sr, nil
}

// --- operations ---

// ListSeries returns the channel's series, oldest first.
func (s *Service) ListSeries(userID, channelID string) (*SeriesListResponse, error) {
	channel, err := s.readableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	list, err := s.store.GetChannelTodos(channelID)
	if err != nil {
		return nil, err
	}
	v := s.newSeriesViewer(userID, channel, list)
	resp := &SeriesListResponse{ChannelID: channelID, Series: []*SeriesView{}, CanWrite: v.writer}
	for _, sr := range list.Series {
		resp.Series = append(resp.Series, v.view(sr))
	}
	return resp, nil
}

// GetSeries returns one series of the channel.
func (s *Service) GetSeries(userID, channelID, seriesID string) (*SeriesView, error) {
	channel, err := s.readableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	list, err := s.store.GetChannelTodos(channelID)
	if err != nil {
		return nil, err
	}
	sr, _ := list.FindSeries(seriesID)
	if sr == nil {
		return nil, notFound("recurring todo not found")
	}
	return s.newSeriesViewer(userID, channel, list).view(sr), nil
}

// CreateSeries adds a series to the channel. A schedule without a time zone takes the
// creator's.
func (s *Service) CreateSeries(userID, channelID string, req CreateSeriesRequest) (*SeriesView, error) {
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
	creatorID, createdVia := userID, ""
	if req.CreatorID != "" && req.CreatorID != userID {
		if err = s.checkOnBehalf(userID, channel, req.CreatorID); err != nil {
			return nil, err
		}
		creatorID, createdVia = req.CreatorID, userID
	}
	now := s.now()
	defaultTZ, err := s.defaultTimezone(req.Schedule, creatorID)
	if err != nil {
		return nil, err
	}
	schedule, err := NormalizeSchedule(req.Schedule, defaultTZ, time.UnixMilli(now))
	if err != nil {
		return nil, err
	}
	var nextAt int64
	if !req.Paused {
		if nextAt, err = nextOccurrence(schedule, now); err != nil {
			return nil, err
		}
	}
	id := s.newID()
	ch, err := s.seriesWrite(userID, channel, nextAt, func(ch *change) error {
		if len(ch.list.Series) >= MaxSeriesPerChannel {
			e := newAPIError(http.StatusConflict, "this channel already has too many recurring todos")
			e.Code = codeTooManySeries
			return e
		}
		ch.list.Series = append(ch.list.Series, &Series{
			ID:           id,
			ChannelID:    channel.Id,
			Message:      message,
			Description:  description,
			AssigneeID:   req.AssigneeID,
			AutoComplete: req.AutoComplete,
			Schedule:     schedule.clone(),
			Paused:       req.Paused,
			CreatorID:    creatorID,
			CreatedVia:   createdVia,
			NextAt:       nextAt,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.changedSeriesView(userID, channel, ch, id)
}

// UpdateSeries edits a series' template and/or schedule. A new schedule takes effect from now;
// a new template applies to the instances created from now on.
func (s *Service) UpdateSeries(userID, channelID, seriesID string, req UpdateSeriesRequest) (*SeriesView, error) {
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
	if req.AssigneeID != nil {
		if err = s.checkAssignee(channel, *req.AssigneeID); err != nil {
			return nil, err
		}
	}
	now := s.now()
	var schedule Schedule
	var nextAt int64
	if req.Schedule != nil {
		// A schedule without a time zone keeps the series' zone, not the editor's: someone
		// in another country fixing a typo must not move every occurrence.
		list, lerr := s.store.GetChannelTodos(channelID)
		if lerr != nil {
			return nil, lerr
		}
		current, _ := list.FindSeries(seriesID)
		if current == nil {
			return nil, notFound("recurring todo not found")
		}
		if schedule, err = NormalizeSchedule(*req.Schedule, current.Schedule.Timezone, time.UnixMilli(now)); err != nil {
			return nil, err
		}
		if nextAt, err = nextOccurrence(schedule, now); err != nil {
			return nil, err
		}
	}
	ch, err := s.seriesWrite(userID, channel, nextAt, func(ch *change) error {
		sr, ferr := findSeries(ch, seriesID, req.ExpectedRevision)
		if ferr != nil {
			return ferr
		}
		if req.Message != nil {
			sr.Message = message
		}
		if req.Description != nil {
			sr.Description = description
		}
		if req.AssigneeID != nil {
			sr.AssigneeID = *req.AssigneeID
		}
		if req.AutoComplete != nil {
			sr.AutoComplete = *req.AutoComplete
		}
		if req.Schedule != nil && !reflect.DeepEqual(sr.Schedule.clone(), schedule.clone()) {
			sr.Schedule = schedule.clone()
			if !sr.Paused {
				sr.NextAt = nextAt
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if ch.unchanged {
		return s.GetSeries(userID, channelID, seriesID)
	}
	return s.changedSeriesView(userID, channel, ch, seriesID)
}

// SetSeriesPaused pauses or resumes a series. A resumed series continues from now: what was
// missed while it was paused is not created.
func (s *Service) SetSeriesPaused(userID, channelID, seriesID string, paused bool, expectedRevision ...int64) (*SeriesView, error) {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	var lowerTo int64
	if !paused {
		// Only a hint for the index (see seriesWrite); the hook computes the stored value. A
		// failure is not ignored: resuming without lowering the index could leave the series
		// unseen by the scheduler.
		list, lerr := s.store.GetChannelTodos(channelID)
		if lerr != nil {
			return nil, lerr
		}
		if sr, _ := list.FindSeries(seriesID); sr != nil {
			if lowerTo, err = nextOccurrence(sr.Schedule, now); err != nil {
				return nil, err
			}
		}
	}
	ch, err := s.seriesWrite(userID, channel, lowerTo, func(ch *change) error {
		sr, ferr := findSeries(ch, seriesID, expected(expectedRevision))
		if ferr != nil || sr.Paused == paused {
			return ferr
		}
		sr.Paused = paused
		sr.NextAt = 0
		if !paused {
			next, nerr := nextOccurrence(sr.Schedule, now)
			if nerr != nil {
				return nerr
			}
			sr.NextAt = next
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if ch.unchanged {
		return s.GetSeries(userID, channelID, seriesID)
	}
	return s.changedSeriesView(userID, channel, ch, seriesID)
}

// DeleteSeries removes a series; the instances it created stay. Only its creator, the bot that
// created it for them, and moderators may delete it.
func (s *Service) DeleteSeries(userID, channelID, seriesID string, expectedRevision ...int64) error {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return err
	}
	moderator := s.isModerator(userID, channel)
	_, err = s.seriesWrite(userID, channel, 0, func(ch *change) error {
		sr, index := ch.list.FindSeries(seriesID)
		if sr == nil {
			return notFound("recurring todo not found")
		}
		if !moderator && !sr.createdBy(userID) {
			return forbidden("only the creator of a recurring todo, the bot that created it for them, or a channel admin can delete it")
		}
		if _, ferr := findSeries(ch, seriesID, expected(expectedRevision)); ferr != nil {
			return ferr
		}
		ch.list.Series = append(ch.list.Series[:index], ch.list.Series[index+1:]...)
		return nil
	})
	return err
}

// maxInstanceAttempts is how many times fireSeries and RunSeries plan an instance again when
// its series' assignee was changed while they were writing it.
const maxInstanceAttempts = 3

// errSeriesChanged is returned by the write of an instance whose series' assignee is no longer
// the one checked when the instance was planned.
var errSeriesChanged = errors.New("the recurring todo was changed while its todo was being created")

// instancePlan is what creating an instance needs from outside its write. Checking the
// assignee asks the server, which a compare-and-set attempt must not do; everything else is
// taken from the series as the attempt reads it (see instanceOp), so an edit of the template
// that lands meanwhile is never lost, and one of the assignee makes the write start over.
type instancePlan struct {
	newID           string
	checkedAssignee string // the series' assignee when it was checked
	assigneeID      string // who the instance goes to: checkedAssignee, or nobody (see instanceAssignee)
}

// planInstance plans an instance of the series as read now.
func (s *Service) planInstance(channel *model.Channel, sr *Series) (*instancePlan, error) {
	assigneeID, err := s.instanceAssignee(channel, sr)
	if err != nil {
		return nil, err
	}
	return &instancePlan{newID: s.newID(), checkedAssignee: sr.AssigneeID, assigneeID: assigneeID}, nil
}

// instanceOp prepares the creation of an instance from the series' template as the write reads
// it, with the planned id and assignee: the caller has checked that sr.AssigneeID is still
// plan.checkedAssignee.
func instanceOp(sr *Series, plan *instancePlan, occurrenceAt int64) *preparedOp {
	assigneeID, autoComplete := plan.assigneeID, sr.AutoComplete
	return &preparedOp{
		Operation:    &Operation{Op: opCreate, AssigneeID: &assigneeID, AutoComplete: &autoComplete},
		newID:        plan.newID,
		status:       StatusOpen,
		message:      sr.Message,
		description:  sr.Description,
		creatorID:    sr.CreatorID,
		createdVia:   sr.CreatedVia,
		seriesID:     sr.ID,
		occurrenceAt: occurrenceAt,
	}
}

// instanceAssignee is the assignee an instance gets: the template's, or nobody if they can no
// longer be assigned todos in the channel (left it, deactivated). Only a failed lookup is an
// error: the occurrence is then left for a later attempt rather than created unassigned.
func (s *Service) instanceAssignee(channel *model.Channel, sr *Series) (string, error) {
	if sr.AssigneeID == "" {
		return "", nil
	}
	err := s.checkAssignee(channel, sr.AssigneeID)
	if err == nil {
		return sr.AssigneeID, nil
	}
	if _, ok := asAPIError(err); !ok {
		return "", err
	}
	s.api.LogWarn("A recurring todo's assignee can no longer be assigned; creating it unassigned",
		"series_id", sr.ID, "assignee_id", sr.AssigneeID, "reason", err.Error())
	return "", nil
}

// RunSeries creates an instance of the series now, outside its schedule, which it does not
// change. It is refused while the series' last instance is still active.
func (s *Service) RunSeries(userID, channelID, seriesID string) (*TodoView, error) {
	channel, err := s.writableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	var plan *instancePlan
	var ch *change
	for attempt := 1; ; attempt++ {
		list, lerr := s.store.GetChannelTodos(channelID)
		if lerr != nil {
			return nil, lerr
		}
		current, _ := list.FindSeries(seriesID)
		if current == nil {
			return nil, notFound("recurring todo not found")
		}
		if plan, err = s.planInstance(channel, current); err != nil {
			return nil, err
		}
		occurrenceAt := s.now()
		ch, err = s.seriesWrite(userID, channel, 0, func(ch *change) error {
			sr, ferr := findSeries(ch, seriesID, nil)
			if ferr != nil {
				return ferr
			}
			if sr.AssigneeID != plan.checkedAssignee {
				return errSeriesChanged
			}
			if prev, _ := ch.list.Find(sr.LastTodoID); prev != nil && prev.IsOpen() {
				return conflictAbout(codePreviousActive, "the previous todo of this recurring todo is still open", prev)
			}
			if err := ch.create(instanceOp(sr, plan, occurrenceAt), userID); err != nil {
				return err
			}
			sr.LastTodoID = plan.newID
			return nil
		})
		if !errors.Is(err, errSeriesChanged) {
			break
		}
		if attempt == maxInstanceAttempts {
			e := newAPIError(http.StatusConflict, "the recurring todo is being changed; try again")
			e.Code = codeRevisionMismatch
			return nil, e
		}
	}
	if err != nil {
		return nil, err
	}
	todo, _ := ch.list.Find(plan.newID)
	if todo == nil {
		return nil, errors.New("the created todo is missing from the stored list")
	}
	return s.newViewer(userID, channel, ch.list).view(todo.Clone()), nil
}

// SeriesInstances returns the channel's todos created by the series, every status.
func (s *Service) SeriesInstances(userID, channelID, seriesID string) (*ListResponse, error) {
	channel, err := s.readableChannel(userID, channelID)
	if err != nil {
		return nil, err
	}
	list, err := s.store.GetChannelTodos(channelID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(seriesID) == "" {
		return nil, badRequest(`give a non-empty "series_id"`)
	}
	var found []*Todo
	for _, t := range list.Ordered(true) {
		if t.SeriesID == seriesID {
			found = append(found, t)
		}
	}
	return s.listResponse(userID, channel, list, found), nil
}

// PreviewSchedule normalizes a schedule and lists its next occurrences from now, for a form
// that shows what it will do. A schedule without a time zone takes the user's.
func (s *Service) PreviewSchedule(userID string, schedule Schedule, count int) (*PreviewResponse, error) {
	if count == 0 {
		count = 5
	}
	if count < 1 || count > maxPreviewCount {
		return nil, badRequest(`"count" must be a number from 1 to 10`)
	}
	now := s.now()
	defaultTZ, err := s.defaultTimezone(schedule, userID)
	if err != nil {
		return nil, err
	}
	normalized, err := NormalizeSchedule(schedule, defaultTZ, time.UnixMilli(now))
	if err != nil {
		return nil, err
	}
	rec, err := NewRecurrence(normalized)
	if err != nil {
		return nil, err
	}
	resp := &PreviewResponse{
		Schedule: normalized,
		RRule:    normalized.RRule(),
		Summary:  normalized.Summary(s.notifier.locale(userID)),
		Next:     []int64{},
	}
	for _, t := range rec.Upcoming(time.UnixMilli(now+1), count) {
		resp.Next = append(resp.Next, t.UnixMilli())
	}
	return resp, nil
}
