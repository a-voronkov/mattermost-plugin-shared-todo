package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigurationDefaults(t *testing.T) {
	var nilCfg *configuration
	assert.True(t, nilCfg.notifyAssignee())
	assert.Equal(t, defaultMaxDoneTodos, nilCfg.maxDoneTodos())

	cfg := &configuration{}
	assert.True(t, cfg.notifyAssignee())
	assert.Equal(t, defaultMaxDoneTodos, cfg.maxDoneTodos())

	for raw, want := range map[string]int{`10`: 10, `"25"`: 25, `0`: defaultMaxDoneTodos, `-3`: defaultMaxDoneTodos, `"x"`: defaultMaxDoneTodos, `null`: defaultMaxDoneTodos} {
		cfg.MaxDoneTodosPerChannel = json.RawMessage(raw)
		assert.Equal(t, want, cfg.maxDoneTodos(), raw)
	}

	var loaded configuration
	require.NoError(t, json.Unmarshal([]byte(`{"NotifyAssignee": false, "MaxDoneTodosPerChannel": 7}`), &loaded))
	assert.False(t, loaded.notifyAssignee())
	assert.Equal(t, 7, loaded.maxDoneTodos())
}

func TestReminderDue(t *testing.T) {
	ms := func(s string) int64 {
		tm, err := time.Parse(time.RFC3339, s)
		require.NoError(t, err)
		return tm.UnixMilli()
	}
	assert.True(t, reminderDue(0, ms("2026-01-02T10:00:00Z"), 0))
	assert.False(t, reminderDue(ms("2026-01-02T08:00:00Z"), ms("2026-01-02T10:00:00Z"), 0), "same day")
	assert.True(t, reminderDue(ms("2026-01-01T20:00:00Z"), ms("2026-01-02T10:00:00Z"), 0), "next day")
	assert.False(t, reminderDue(ms("2026-01-01T23:30:00Z"), ms("2026-01-02T00:10:00Z"), 0), "less than an hour")
	// UTC+3 (offset -180): 22:00Z and 23:30Z are 01:00 and 02:30 of the same local day.
	assert.False(t, reminderDue(ms("2026-01-01T22:00:00Z"), ms("2026-01-01T23:30:00Z"), -180))
	// 20:00Z is 23:00 local, 22:00Z is 01:00 next local day.
	assert.True(t, reminderDue(ms("2026-01-01T20:00:00Z"), ms("2026-01-01T22:00:00Z"), -180))
}

func TestReminderSendsOncePerDay(t *testing.T) {
	f := newFixture(t)
	_, err := f.svc.Create(f.alice.Id, f.town.Id, CreateRequest{Message: "daily", AssigneeID: f.bob.Id})
	require.NoError(t, err)
	reminder := NewReminder(f.api, f.store, f.svc.notifier, f.svc)

	todos, _ := f.svc.Assigned(f.bob.Id)
	before := len(f.api.dmsTo(f.bob.Id))
	reminder.MaybeSend(f.bob.Id, todos, 0)
	reminder.MaybeSend(f.bob.Id, todos, 0)
	dms := f.api.dmsTo(f.bob.Id)
	require.Len(t, dms, before+1)
	assert.Contains(t, dms[len(dms)-1].Message, "Daily summary")
	assert.Contains(t, dms[len(dms)-1].Message, "* daily (TOWN)")

	require.NoError(t, f.store.SetReminderEnabled(f.alice.Id, false))
	reminder.MaybeSend(f.alice.Id, todos, 0)
	assert.Empty(t, f.api.dmsTo(f.alice.Id))
}

func TestTranslations(t *testing.T) {
	assert.Equal(t, "ru", language("ru"))
	assert.Equal(t, "ru", language("ru-RU"))
	assert.Equal(t, "en", language(""))
	assert.Equal(t, "en", language("de"))
	assert.Equal(t, "Todo added and assigned to @bob.", tr("en", "cmd.add.assigned", "user", "bob"))
	assert.Equal(t, "unknown.key", tr("ru", "unknown.key"))

	// Every Russian key exists in English and vice versa.
	for key := range translations["en"] {
		_, ok := translations["ru"][key]
		assert.True(t, ok, "missing ru translation for %s", key)
	}
	for key := range translations["ru"] {
		_, ok := translations["en"][key]
		assert.True(t, ok, "missing en translation for %s", key)
	}
}

func runCommand(f *fixture, user *model.User, channel *model.Channel, command string) string {
	runner := &commandRunner{api: f.api, service: f.svc, store: f.store, botID: f.bot.Id, locale: user.Locale,
		args: &model.CommandArgs{UserId: user.Id, ChannelId: channel.Id, Command: command}}
	return runner.run()
}

func TestCommands(t *testing.T) {
	f := newFixture(t)

	assert.Contains(t, runCommand(f, f.alice, f.town, "/todo"), "no open todos")
	assert.Contains(t, runCommand(f, f.alice, f.town, "/todo add"), "Write the todo after")

	assert.Equal(t, "Todo added.", runCommand(f, f.alice, f.town, "/todo add   Buy   milk"))
	assert.Equal(t, "Todo added and assigned to @bob.", runCommand(f, f.alice, f.town, "/todo add @bob Fix the build"))
	// An unknown @name is not silently dropped, and nothing is added; "\@" escapes it.
	assert.Contains(t, runCommand(f, f.alice, f.town, "/todo add @nobody knows"), "There is no user @nobody")
	assert.Equal(t, "Todo added.", runCommand(f, f.alice, f.town, "/todo add \\@here is literal"))
	// Any whitespace separates the name, trailing punctuation is ignored, keywords ignore case.
	assert.Equal(t, "Todo added and assigned to @bob.", runCommand(f, f.alice, f.town, "/todo ADD @Bob,\tTabbed"))
	assert.Equal(t, "Todo added and assigned to @bob.", runCommand(f, f.alice, f.town, "/todo add @bob\nOn a new line"))
	assert.Contains(t, runCommand(f, f.alice, f.town, "/todo add @carol Not a member"), "must be a member of the channel")

	list := runCommand(f, f.bob, f.town, "/todo list")
	assert.Contains(t, list, "* Buy   milk")
	assert.Contains(t, list, "* Fix the build (assigned to @bob)")
	assert.Contains(t, list, "* \\@here is literal")
	assert.Contains(t, list, "* Tabbed (assigned to @bob)")
	assert.Contains(t, list, "* On a new line (assigned to @bob)")
	assert.NotContains(t, list, "nobody")

	mine := runCommand(f, f.bob, f.town, "/todo mine")
	assert.Contains(t, mine, "* Fix the build (TOWN)")

	resp, _ := f.svc.List(f.alice.Id, f.town.Id, false)
	for _, td := range resp.Todos {
		if td.Message == "Buy   milk" {
			_, err := f.svc.Complete(f.bob.Id, f.town.Id, td.ID)
			require.NoError(t, err)
		}
	}
	assert.NotContains(t, runCommand(f, f.alice, f.town, "/todo list"), "milk")
	assert.Contains(t, runCommand(f, f.alice, f.town, "/todo list all"), "* ~~Buy   milk~~ (completed by @bob)")

	assert.Contains(t, runCommand(f, f.alice, f.town, "/todo settings summary off"), "off")
	enabled, _ := f.store.GetReminderEnabled(f.alice.Id)
	assert.False(t, enabled)
	assert.Contains(t, runCommand(f, f.alice, f.town, "/todo settings summary maybe"), "Use `/todo settings summary on`")

	assert.Contains(t, runCommand(f, f.alice, f.town, "/todo frobnicate"), "Unknown command `frobnicate`")
	assert.Contains(t, runCommand(f, f.carol, f.town, "/todo list"), "channel not found")

	f.alice.Locale = "ru"
	assert.Contains(t, runCommand(f, f.alice, f.town, "/todo help"), "Общий список задач")
}

func TestHTTPRoutes(t *testing.T) {
	f := newFixture(t)
	router := newRouter(f.api, f.svc, f.store, f.svc.notifier)

	do := func(user *model.User, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if user != nil {
			req.Header.Set("Mattermost-User-ID", user.Id)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	base := "/api/v1/channels/" + f.town.Id + "/todos"

	assert.Equal(t, http.StatusUnauthorized, do(nil, http.MethodGet, base, "").Code)

	rec := do(f.alice, http.MethodPost, base, `{"message":"via http","assignee_id":"`+f.bob.Id+`"}`)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var created TodoView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	assert.Equal(t, "via http", created.Message)
	assert.True(t, created.CanDelete)

	rec = do(f.alice, http.MethodPost, base, `{"message":""}`)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.JSONEq(t, `{"error":"message must not be empty"}`, rec.Body.String())

	assert.Equal(t, http.StatusBadRequest, do(f.alice, http.MethodPost, base, `{not json`).Code)

	rec = do(f.bob, http.MethodGet, base+"?include_done=true", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var list ListResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
	require.Len(t, list.Todos, 1)
	assert.False(t, list.Todos[0].CanDelete)

	todoPath := base + "/" + created.ID
	assert.Equal(t, http.StatusOK, do(f.bob, http.MethodPatch, todoPath, `{"description":"more"}`).Code)
	assert.Equal(t, http.StatusOK, do(f.bob, http.MethodPost, todoPath+"/complete", "").Code)
	assert.Equal(t, http.StatusOK, do(f.bob, http.MethodPost, todoPath+"/reopen", "").Code)
	assert.Equal(t, http.StatusOK, do(f.bob, http.MethodPost, todoPath+"/assign", `{"assignee_id":""}`).Code)
	assert.Equal(t, http.StatusForbidden, do(f.bob, http.MethodDelete, todoPath, "").Code)

	rec = do(f.alice, http.MethodGet, "/api/v1/channels/"+f.town.Id+"/members?term=b", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"username":"bob"`)

	rec = do(f.alice, http.MethodGet, "/api/v1/assigned", "")
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"todos":[],"total":0}`, rec.Body.String())

	assert.Equal(t, http.StatusNoContent, do(f.alice, http.MethodDelete, todoPath, "").Code)
	assert.Equal(t, http.StatusNotFound, do(f.alice, http.MethodGet, "/api/v1/nope", "").Code)
}
