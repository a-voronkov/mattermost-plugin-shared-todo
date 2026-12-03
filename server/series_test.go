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

// The fixture's clock starts at 2023-11-14T22:13:20Z, a Tuesday.
const (
	nov15at9 = int64(1_700_038_800_000) // 2023-11-15T09:00:00Z
	day      = int64(24 * 60 * 60 * 1000)
)

func dailyAt9UTC() Schedule {
	return Schedule{Freq: FreqDaily, Times: []string{"09:00"}, Timezone: "UTC", Start: "2023-11-14"}
}

func (f *fixture) storedSeries(t *testing.T, id string) *Series {
	t.Helper()
	list, err := f.store.GetChannelTodos(f.town.Id)
	require.NoError(t, err)
	sr, _ := list.FindSeries(id)
	require.NotNil(t, sr, "series %s not stored", id)
	return sr
}

func (f *fixture) instances(t *testing.T, seriesID string) []*TodoView {
	t.Helper()
	resp, err := f.svc.SeriesInstances(f.alice.Id, f.town.Id, seriesID)
	require.NoError(t, err)
	return resp.Todos
}

func (f *fixture) index(t *testing.T) map[string]seriesIndexEntry {
	t.Helper()
	index, err := f.store.GetSeriesIndex()
	require.NoError(t, err)
	return index
}

func TestSeriesCreateAndList(t *testing.T) {
	f := newFixture(t)
	created, err := f.svc.CreateSeries(f.alice.Id, f.town.Id, CreateSeriesRequest{
		Message:    "  water the plants ",
		AssigneeID: f.bob.Id,
		Schedule:   dailyAt9UTC(),
	})
	require.NoError(t, err)
	assert.Equal(t, "water the plants", created.Message)
	assert.Equal(t, int64(1), created.Revision)
	assert.Equal(t, f.alice.Id, created.CreatorID)
	assert.Equal(t, 1, created.Schedule.Interval, "normalized")
	assert.Equal(t, nov15at9, created.NextAt)
	assert.Equal(t, []int64{nov15at9, nov15at9 + day, nov15at9 + 2*day}, created.Next)
	assert.NotEmpty(t, created.Summary)
	assert.Contains(t, created.RRule, "FREQ=DAILY")
	assert.True(t, created.CanDelete)
	assert.Empty(t, created.ActiveInstanceID)

	list, err := f.store.GetChannelTodos(f.town.Id)
	require.NoError(t, err)
	assert.Equal(t, seriesIndexEntry{NextAt: nov15at9, Rev: list.Rev}, f.index(t)[f.town.Id])

	events := f.api.eventsNamed(WSEventRecurringChanged)
	require.Len(t, events, 1)
	assert.Equal(t, created.ID, events[0].Payload["series_ids"])
	assert.Equal(t, f.town.Id, events[0].Broadcast.ChannelId)
	assert.Empty(t, f.api.eventsNamed(WSEventTodosChanged), "no todo changed")

	todos, err := f.svc.List(f.bob.Id, f.town.Id, false)
	require.NoError(t, err)
	assert.Equal(t, 1, todos.SeriesCount)
	assert.Empty(t, todos.Todos)

	forBob, err := f.svc.ListSeries(f.bob.Id, f.town.Id)
	require.NoError(t, err)
	require.Len(t, forBob.Series, 1)
	assert.False(t, forBob.Series[0].CanDelete, "bob neither created it nor moderates")
	assert.True(t, forBob.CanWrite)

	_, err = f.svc.ListSeries(f.carol.Id, f.town.Id)
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
	_, err = f.svc.GetSeries(f.alice.Id, f.town.Id, model.NewId())
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
}

func TestSeriesTakesTheCreatorsTimezone(t *testing.T) {
	f := newFixture(t)
	f.alice.Timezone = model.StringMap{"useAutomaticTimezone": "false", "manualTimezone": "Europe/Berlin"}
	schedule := dailyAt9UTC()
	schedule.Timezone = ""
	created, err := f.svc.CreateSeries(f.alice.Id, f.town.Id, CreateSeriesRequest{Message: "m", Schedule: schedule})
	require.NoError(t, err)
	assert.Equal(t, "Europe/Berlin", created.Schedule.Timezone)
	assert.Equal(t, nov15at9-60*60*1000, created.NextAt, "09:00 in Berlin is 08:00 UTC in November")

	// An edit without a time zone keeps the series' zone, whoever edits it.
	f.bob.Timezone = model.StringMap{"useAutomaticTimezone": "false", "manualTimezone": "Asia/Tokyo"}
	schedule.Times = []string{"10:00"}
	edited, err := f.svc.UpdateSeries(f.bob.Id, f.town.Id, created.ID, UpdateSeriesRequest{Schedule: &schedule})
	require.NoError(t, err)
	assert.Equal(t, "Europe/Berlin", edited.Schedule.Timezone)
}

func TestSeriesValidationAndPermissions(t *testing.T) {
	f := newFixture(t)
	create := func(userID string, req CreateSeriesRequest) error {
		_, err := f.svc.CreateSeries(userID, f.town.Id, req)
		return err
	}
	assert.Equal(t, http.StatusBadRequest, statusOf(t, create(f.alice.Id, CreateSeriesRequest{Message: " ", Schedule: dailyAt9UTC()})))
	assert.Equal(t, http.StatusBadRequest, statusOf(t, create(f.alice.Id, CreateSeriesRequest{Message: "m", Schedule: Schedule{Times: []string{"09:00"}}})))
	assert.Equal(t, http.StatusBadRequest, statusOf(t, create(f.alice.Id, CreateSeriesRequest{Message: "m", AssigneeID: f.carol.Id, Schedule: dailyAt9UTC()})), "not a member")
	assert.Equal(t, http.StatusNotFound, statusOf(t, create(f.carol.Id, CreateSeriesRequest{Message: "m", Schedule: dailyAt9UTC()})))
	assert.Equal(t, http.StatusForbidden, statusOf(t, create(f.alice.Id, CreateSeriesRequest{Message: "m", CreatorID: f.bob.Id, Schedule: dailyAt9UTC()})), "only bots act for others")

	f.api.denied[permKey(f.bob.Id, f.town.Id, model.PermissionCreatePost)] = true
	assert.Equal(t, http.StatusForbidden, statusOf(t, create(f.bob.Id, CreateSeriesRequest{Message: "m", Schedule: dailyAt9UTC()})))
	delete(f.api.denied, permKey(f.bob.Id, f.town.Id, model.PermissionCreatePost))

	agent := f.api.addUser("agent")
	agent.IsBot = true
	f.api.members[f.town.Id][agent.Id] = true
	forAlice, err := f.svc.CreateSeries(agent.Id, f.town.Id, CreateSeriesRequest{Message: "m", CreatorID: f.alice.Id, Schedule: dailyAt9UTC()})
	require.NoError(t, err)
	assert.Equal(t, f.alice.Id, forAlice.CreatorID)
	assert.Equal(t, agent.Id, forAlice.CreatedVia)

	for i := 1; i < MaxSeriesPerChannel; i++ {
		require.NoError(t, create(f.alice.Id, CreateSeriesRequest{Message: "m", Schedule: dailyAt9UTC()}))
	}
	err = create(f.alice.Id, CreateSeriesRequest{Message: "one too many", Schedule: dailyAt9UTC()})
	assert.Equal(t, codeTooManySeries, apiErr(t, err).Code)
	assert.Equal(t, http.StatusConflict, apiErr(t, err).Status)
}

func TestSeriesUpdatePauseResumeDelete(t *testing.T) {
	f := newFixture(t)
	created, err := f.svc.CreateSeries(f.alice.Id, f.town.Id, CreateSeriesRequest{Message: "m", Schedule: dailyAt9UTC()})
	require.NoError(t, err)

	edited, err := f.svc.UpdateSeries(f.bob.Id, f.town.Id, created.ID, UpdateSeriesRequest{Message: ptr("renamed"), ExpectedRevision: ptr(int64(1))})
	require.NoError(t, err)
	assert.Equal(t, int64(2), edited.Revision)
	assert.Equal(t, f.bob.Id, edited.UpdatedBy)
	assert.Equal(t, nov15at9, edited.NextAt, "a template change keeps the schedule")

	_, err = f.svc.UpdateSeries(f.bob.Id, f.town.Id, created.ID, UpdateSeriesRequest{Message: ptr("again"), ExpectedRevision: ptr(int64(1))})
	ae := apiErr(t, err)
	assert.Equal(t, codeRevisionMismatch, ae.Code)
	require.NotNil(t, ae.SeriesView)
	assert.Equal(t, "renamed", ae.SeriesView.Message, "the stored series")

	unchanged, err := f.svc.UpdateSeries(f.bob.Id, f.town.Id, created.ID, UpdateSeriesRequest{Message: ptr("renamed")})
	require.NoError(t, err)
	assert.Equal(t, int64(2), unchanged.Revision, "asking for the current state changes nothing")

	evening := dailyAt9UTC()
	evening.Times = []string{"18:00"}
	rescheduled, err := f.svc.UpdateSeries(f.alice.Id, f.town.Id, created.ID, UpdateSeriesRequest{Schedule: &evening})
	require.NoError(t, err)
	assert.Equal(t, nov15at9+9*60*60*1000, rescheduled.NextAt, "a new schedule counts from now")
	assert.Equal(t, rescheduled.NextAt, f.index(t)[f.town.Id].NextAt)

	paused, err := f.svc.SetSeriesPaused(f.bob.Id, f.town.Id, created.ID, true)
	require.NoError(t, err)
	assert.True(t, paused.Paused)
	assert.Zero(t, paused.NextAt)
	assert.Empty(t, paused.Next)
	assert.Zero(t, f.index(t)[f.town.Id].NextAt, "nothing is due in the channel")
	assert.NotZero(t, f.index(t)[f.town.Id].IdleSince, "kept, idle")
	again, err := f.svc.SetSeriesPaused(f.bob.Id, f.town.Id, created.ID, true)
	require.NoError(t, err)
	assert.Equal(t, paused.Revision, again.Revision)

	resumed, err := f.svc.SetSeriesPaused(f.bob.Id, f.town.Id, created.ID, false, paused.Revision)
	require.NoError(t, err)
	assert.False(t, resumed.Paused)
	assert.Equal(t, rescheduled.NextAt, resumed.NextAt)
	assert.Contains(t, f.index(t), f.town.Id)

	err = f.svc.DeleteSeries(f.bob.Id, f.town.Id, created.ID)
	assert.Equal(t, http.StatusForbidden, statusOf(t, err))
	err = f.svc.DeleteSeries(f.alice.Id, f.town.Id, created.ID, 1)
	assert.Equal(t, codeRevisionMismatch, apiErr(t, err).Code)
	require.NoError(t, f.svc.DeleteSeries(f.alice.Id, f.town.Id, created.ID, resumed.Revision))
	_, err = f.svc.GetSeries(f.alice.Id, f.town.Id, created.ID)
	assert.Equal(t, http.StatusNotFound, statusOf(t, err))
	assert.Zero(t, f.index(t)[f.town.Id].NextAt, "idle until the scheduler removes it")
	last := f.api.eventsNamed(WSEventRecurringChanged)
	assert.Equal(t, created.ID, last[len(last)-1].Payload["deleted_ids"])

	// In a DM, any member may delete.
	inDM, err := f.svc.CreateSeries(f.alice.Id, f.dm.Id, CreateSeriesRequest{Message: "m", Schedule: dailyAt9UTC()})
	require.NoError(t, err)
	require.NoError(t, f.svc.DeleteSeries(f.bob.Id, f.dm.Id, inDM.ID))
}

func TestRunSeries(t *testing.T) {
	f := newFixture(t)
	sr, err := f.svc.CreateSeries(f.alice.Id, f.town.Id, CreateSeriesRequest{Message: "stand-up notes", AssigneeID: f.bob.Id, AutoComplete: true, Schedule: dailyAt9UTC()})
	require.NoError(t, err)

	first, err := f.svc.RunSeries(f.alice.Id, f.town.Id, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, "stand-up notes", first.Message)
	assert.Equal(t, sr.ID, first.SeriesID)
	assert.NotZero(t, first.OccurrenceAt)
	assert.Equal(t, f.alice.Id, first.CreatorID)
	assert.Empty(t, first.CreatedVia)
	assert.Equal(t, f.bob.Id, first.AssigneeID)
	assert.True(t, first.AutoComplete)
	assert.True(t, first.CanDelete)
	assert.Equal(t, nov15at9, f.storedSeries(t, sr.ID).NextAt, "run does not touch the schedule")
	assert.Equal(t, first.ID, f.storedSeries(t, sr.ID).LastTodoID)

	dms := f.api.dmsTo(f.bob.Id)
	require.Len(t, dms, 1)
	assert.Contains(t, dms[0].Message, "recurring todo")
	require.NotEmpty(t, f.api.eventsNamed(WSEventTodosChanged))

	view, err := f.svc.GetSeries(f.alice.Id, f.town.Id, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, first.ID, view.ActiveInstanceID)

	_, err = f.svc.RunSeries(f.alice.Id, f.town.Id, sr.ID)
	ae := apiErr(t, err)
	assert.Equal(t, codePreviousActive, ae.Code)
	require.NotNil(t, ae.View)
	assert.Equal(t, first.ID, ae.View.ID)

	_, err = f.svc.Complete(f.bob.Id, f.town.Id, first.ID)
	require.NoError(t, err)
	second, err := f.svc.RunSeries(f.bob.Id, f.town.Id, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, f.alice.Id, second.CreatorID, "an instance is the series' todo, whoever runs it")
	assert.Len(t, f.api.dmsTo(f.bob.Id), 1, "bob ran it himself: no DM")
	assert.Len(t, f.instances(t, sr.ID), 2)

	history, err := f.svc.History(f.alice.Id, f.town.Id, second.ID)
	require.NoError(t, err)
	require.NotEmpty(t, history)
	assert.Equal(t, sr.ID, history[len(history)-1].Changes["series_id"].To)

	// The series is gone; its instances stay, as ordinary todos.
	require.NoError(t, f.svc.DeleteSeries(f.alice.Id, f.town.Id, sr.ID))
	assert.Len(t, f.instances(t, sr.ID), 2)
	_, err = f.svc.SeriesInstances(f.alice.Id, f.town.Id, " ")
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))
}

func TestRunSeriesWithAnAssigneeWhoLeft(t *testing.T) {
	f := newFixture(t)
	sr, err := f.svc.CreateSeries(f.alice.Id, f.town.Id, CreateSeriesRequest{Message: "m", AssigneeID: f.bob.Id, Schedule: dailyAt9UTC()})
	require.NoError(t, err)
	delete(f.api.members[f.town.Id], f.bob.Id)
	instance, err := f.svc.RunSeries(f.alice.Id, f.town.Id, sr.ID)
	require.NoError(t, err)
	assert.Empty(t, instance.AssigneeID)
	assert.Equal(t, f.bob.Id, f.storedSeries(t, sr.ID).AssigneeID, "the template keeps them, they may come back")
}

func TestPreviewSchedule(t *testing.T) {
	f := newFixture(t)
	f.alice.Locale = "ru"
	preview, err := f.svc.PreviewSchedule(f.alice.Id, dailyAt9UTC(), 0)
	require.NoError(t, err)
	assert.Equal(t, []int64{nov15at9, nov15at9 + day, nov15at9 + 2*day, nov15at9 + 3*day, nov15at9 + 4*day}, preview.Next)
	assert.Equal(t, 1, preview.Schedule.Interval)
	assert.Contains(t, preview.Summary, "09:00")
	assert.Equal(t, preview.Schedule.Summary("ru"), preview.Summary, "in the user's language")

	_, err = f.svc.PreviewSchedule(f.alice.Id, dailyAt9UTC(), 11)
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))
	_, err = f.svc.PreviewSchedule(f.alice.Id, Schedule{Freq: "hourly"}, 1)
	assert.Equal(t, http.StatusBadRequest, statusOf(t, err))
}

func TestHTTPSeriesRoutes(t *testing.T) {
	f := newFixture(t)
	router := newRouter(f.api, f.svc, f.store, f.svc.notifier)
	do := func(method, path, body string, headers ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		req.Header.Set("Mattermost-User-ID", f.alice.Id)
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	base := "/channels/" + f.town.Id + "/recurring"
	body := `{"message":"report","assignee_id":"` + f.bob.Id + `","schedule":{"freq":"weekly","weekdays":["MO","FR"],"times":["09:00"],"timezone":"UTC","start":"2023-11-14"}}`

	rec := do(http.MethodPost, base, body, "Idempotency-Key", "k1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var sr SeriesView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sr))
	assert.Equal(t, []string{"MO", "FR"}, sr.Schedule.Weekdays)

	replay := do(http.MethodPost, base, body, "Idempotency-Key", "k1")
	assert.Equal(t, http.StatusCreated, replay.Code)
	assert.Equal(t, "true", replay.Header().Get("Idempotent-Replayed"))
	assert.JSONEq(t, rec.Body.String(), replay.Body.String())

	rec = do(http.MethodPost, base, `{"message":"x","schedule":{"freq":"daily","times":["09:00"],"tz":"UTC"}}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "unknown field inside the schedule")
	assert.Contains(t, rec.Body.String(), "tz")

	rec = do(http.MethodGet, base, "")
	require.Equal(t, http.StatusOK, rec.Code)
	var listed SeriesListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listed))
	require.Len(t, listed.Series, 1)

	assert.Equal(t, http.StatusOK, do(http.MethodGet, base+"/"+sr.ID, "").Code)
	rec = do(http.MethodPatch, base+"/"+sr.ID, `{"message":"weekly report","expected_revision":1}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec = do(http.MethodPatch, base+"/"+sr.ID, `{"message":"x","expected_revision":1}`)
	require.Equal(t, http.StatusConflict, rec.Code)
	var conflictBody struct {
		Code   string      `json:"code"`
		Series *SeriesView `json:"series"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &conflictBody))
	assert.Equal(t, codeRevisionMismatch, conflictBody.Code)
	assert.Equal(t, "weekly report", conflictBody.Series.Message)

	assert.Equal(t, http.StatusOK, do(http.MethodPost, base+"/"+sr.ID+"/pause", "").Code)
	assert.Equal(t, http.StatusOK, do(http.MethodPost, base+"/"+sr.ID+"/resume", `{"expected_revision":3}`).Code)
	assert.Equal(t, http.StatusBadRequest, do(http.MethodPost, base+"/"+sr.ID+"/run", `{"now":true}`).Code)
	rec = do(http.MethodPost, base+"/"+sr.ID+"/run", "")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	rec = do(http.MethodPost, base+"/"+sr.ID+"/run", "")
	require.Equal(t, http.StatusConflict, rec.Code)
	assert.Contains(t, rec.Body.String(), codePreviousActive)

	rec = do(http.MethodGet, "/channels/"+f.town.Id+"/todos?series_id="+sr.ID, "")
	require.Equal(t, http.StatusOK, rec.Code)
	var instances ListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &instances))
	require.Len(t, instances.Todos, 1)
	assert.Equal(t, 1, instances.SeriesCount)

	rec = do(http.MethodPost, "/recurring/preview", `{"schedule":{"freq":"daily","times":["09:00"],"timezone":"UTC"},"count":2}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var preview PreviewResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &preview))
	assert.Len(t, preview.Next, 2)
	assert.Equal(t, http.StatusBadRequest, do(http.MethodPost, "/recurring/preview", `{}`).Code)

	assert.Equal(t, http.StatusBadRequest, do(http.MethodDelete, base+"/"+sr.ID+"?expected_revision=x", "").Code)
	assert.Equal(t, http.StatusNoContent, do(http.MethodDelete, base+"/"+sr.ID, "").Code)
	assert.Equal(t, http.StatusNotFound, do(http.MethodGet, base+"/"+sr.ID, "").Code)
}
