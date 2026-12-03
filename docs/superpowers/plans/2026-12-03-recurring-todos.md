# Recurring Todos Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Series (a todo template + a schedule) that create ordinary todos in a channel when an occurrence comes, with a REST resource and a sidebar UI to manage them.

**Architecture:** Pure calendar code (`server/schedule.go`) computes occurrences. Series are stored in the channel's KV value next to its todos, so creating an instance and advancing the series is one compare-and-set write. A cluster job ticks every minute, guided by a hint index `rec_idx`. The webapp gets a split "Add todo" button, a recurring form with a server-side preview, and a "Show recurring" section.

**Tech Stack:** Go 1.22 plugin (`server/public` v0.1.9, `pluginapi/cluster`), React (host externals only, React 18 and 19), Jest, Playwright e2e.

**Spec:** `docs/superpowers/specs/2026-12-03-recurring-todos-design.md`

## Global Constraints

- Every rule of the spec is normative; where this plan and the spec differ, the spec wins.
- Repository language is English (code, comments, commits, docs); UI strings in English and Russian.
- No local heavy runs (go test, npm test, lint, builds) on the workstation: verification is the
  GitHub Actions CI of a `wip/**` branch or the PR. `gofmt` on changed Go files is fine locally.
- Go: no new module dependencies except packages of `github.com/mattermost/mattermost/server/public`
  already required (`pluginapi/cluster`); embed `time/tzdata`.
- Webapp: no new runtime dependencies; only host externals (`react`, `react-dom`, `redux`, `react-redux`).
- Limits: 100 series per channel; `interval` 1..99; 1..24 times; message ≤ 4000, description ≤ 16000.
- Plugin version becomes `0.4.0` (`plugin.json`, `webapp/package.json` if it carries the version).

## File Structure

| File | Lane | Responsibility |
|---|---|---|
| `server/schedule.go` (new) | A | `Schedule`, `MonthNth`, normalization/validation, occurrence math, RRULE |
| `server/schedule_text.go` (new) | A | `Schedule.Summary(locale)` in en/ru |
| `server/schedule_test.go` (new) | A | table tests of the above |
| `server/series.go` (new) | B | `Series`, `SeriesView`, service CRUD (create/get/list/patch/pause/resume/run/delete), `?series_id` |
| `server/scheduler.go` (new) | B | `Scheduler.Tick(now)`, firing a series, index maintenance, hourly re-read |
| `server/store.go` | B | `ChannelTodos.Series`, `rec_idx` get/lower/set |
| `server/todo.go` | B | `Todo.SeriesID`, `Todo.OccurrenceAt` |
| `server/ops.go` | B | `apply` accepts a hook run inside the CAS loop; create carries series fields |
| `server/effects.go`, `server/notify.go`, `server/i18n.go` | B | `noticeRecurring` DM, `recurring_changed` event |
| `server/history.go` | B | `series_id`, `occurrence_at` in the created entry |
| `server/http.go` | B | routes of §3 |
| `server/plugin.go`, `server/api_subset.go` | B | start/stop the cluster job; `OnDeactivate` |
| `server/series_test.go`, `server/scheduler_test.go` (new) | B | service and scheduler tests with the fake API |
| `docs/DESIGN.md` | B | document series, endpoints, events, storage |
| `webapp/src/types.ts`, `client.ts`, `actions.ts`, `reducer.ts`, `data.ts` | C | series types, API methods, state |
| `webapp/src/components/AddButton.tsx` (new) | C | split button + menu |
| `webapp/src/components/RecurringForm.tsx` (new) | C | create/edit form with preview |
| `webapp/src/components/RecurringSection.tsx` (new) | C | "Show recurring" list and actions |
| `webapp/src/components/SidebarRight.tsx`, `TodoItem.tsx`, `index.tsx`, `i18n.ts`, `styles.scss` | C | wiring, `↻` mark, WS handler, strings |
| `webapp/src/**/*.test.ts(x)` | C | tests |
| `e2e/ui.mjs` | C | create a series, run it, see `↻` |

Lanes A and C run in parallel with B; B codes against A's interface below and integrates A's
file when it lands. C codes against the REST contract of the spec.

---

### Task 1 (lane A): Schedule model, validation and occurrences

**Files:** Create `server/schedule.go`, `server/schedule_text.go`, `server/schedule_test.go`.

**Interfaces — Produces (exact):**

```go
type Schedule struct {
    Freq      string    `json:"freq"`
    Interval  int       `json:"interval"`
    Weekdays  []string  `json:"weekdays,omitempty"`
    MonthDays []int     `json:"month_days,omitempty"`
    MonthNth  *MonthNth `json:"month_nth,omitempty"`
    Times     []string  `json:"times"`
    Timezone  string    `json:"timezone"`
    Start     string    `json:"start"`
    Until     string    `json:"until,omitempty"`
}
type MonthNth struct {
    Ordinal int    `json:"ordinal"`
    Weekday string `json:"weekday"`
}

const (
    FreqDaily = "daily"; FreqWeekly = "weekly"; FreqMonthly = "monthly"
    MaxScheduleInterval = 99
    MaxScheduleTimes    = 24
)

// NormalizeSchedule validates s and returns its normalized form (defaults filled, lists
// deduplicated and sorted). defaultTZ is used when s.Timezone is "" ("" → "UTC"); today is
// the current instant, used for an empty Start (today in the schedule's zone). Errors are
// badRequest(...) values naming the field.
func NormalizeSchedule(s Schedule, defaultTZ string, today time.Time) (Schedule, error)

// Occurrences of a normalized schedule.
type Recurrence struct { /* compiled: location, parsed dates and times */ }
func NewRecurrence(s Schedule) (*Recurrence, error) // s must be normalized; error only on corrupt stored data
func (r *Recurrence) NextAfter(t time.Time) (time.Time, bool)     // first occurrence strictly after t
func (r *Recurrence) LatestAtOrBefore(t time.Time) (time.Time, bool) // last occurrence <= t, false if none
func (r *Recurrence) Upcoming(from time.Time, n int) []time.Time  // first n occurrences >= from

func (s Schedule) RRule() string            // informational, see spec
func (s Schedule) Summary(locale string) string // "Every weekday at 09:00 and 13:00 (Europe/Moscow)"; locale "ru*" → Russian
```

`badRequest` already exists in `server/errors.go`. Do not edit any other server file.

- [ ] **Step 1: Tests for normalization** — table test `TestNormalizeSchedule` covering: missing
  freq; unknown freq; interval 0 → 1, 100 → error; weekly without weekdays → error; weekdays
  `["fr","MO","MO"]` → error for lower case, `["FR","MO","MO"]` → `["MO","FR"]`; weekdays with
  daily → error; monthly with both/neither of month_days and month_nth → error; month day 0, 32,
  -2 → error; `[31,-1,1,1]` → `[1,31,-1]`; month_nth ordinal 0, 5, -2 → error; times empty, 25
  entries, `"24:00"`, `"9:00"` → error (exactly `HH:MM`); `["13:00","09:00","09:00"]` →
  `["09:00","13:00"]`; timezone `"Mars/Base"` → error, `""` with defaultTZ `"Europe/Berlin"` →
  `"Europe/Berlin"`, `""` with `""` → `"UTC"`; start `""` → today's date in the zone (use
  `today = 2026-12-03T23:30Z` with `Asia/Tokyo` → `"2026-12-04"`); start `"2026-02-30"` → error;
  until before start → error.
- [ ] **Step 2: Implement `NormalizeSchedule`** until the test passes.
- [ ] **Step 3: Tests for occurrences** — `TestRecurrence` with fixed instants:
  - daily interval 2 from 2026-12-01 at 09:00 UTC: `NextAfter(2026-12-01T09:00Z)` = 12-03 09:00;
    `LatestAtOrBefore(2026-12-04T10:00Z)` = 12-03 09:00; `LatestAtOrBefore` before start → false.
  - weekly interval 2, `["MO","FR"]`, start Wed 2026-12-02: occurrences Fri 12-04, (skip week of
    12-07), Mon 12-14, Fri 12-18 …
  - monthly `[31]` from 2027-01-01: Jan 31, Mar 31, May 31 (Feb, Apr skipped); `[-1]`: Jan 31,
    Feb 28, Mar 31; `[30,-1]` in February 2028 → one occurrence (Feb 29); interval 3.
  - monthly nth `{-1,"FR"}` and `{1,"MO"}` across several months.
  - several times: `["09:00","13:00","18:30"]` daily, `Upcoming` returns them in order across days.
  - until inclusive: last occurrence on the until date, `NextAfter` after it → false.
  - DST gap: `America/New_York`, daily 02:30, 2027-03-14 → 03:30 EDT (07:30Z); DST overlap:
    daily 01:30, 2027-11-07 → the first 01:30 (EDT, 05:30Z). Same checks for `Europe/Berlin`
    (2027-03-28 gap at 02:00, 2027-10-31 overlap at 02:00).
  - `LatestAtOrBefore` far after start (3 years of 24 times a day) completes quickly (< 50 ms):
    implement it by stepping days backwards from t, not by iterating forward from start.
- [ ] **Step 4: Implement `Recurrence`** — iterate days in the schedule's location; for a day,
  `matches(day)`; build each time with an explicit gap/overlap rule (compute `time.Date`, then
  verify the wall clock; for a gap add the gap length; for an overlap pick the earlier instant).
  Bound every search (e.g. 400 days for daily/weekly look-ahead × interval, 12 × interval × 31
  months for monthly) and return false past `until`.
- [ ] **Step 5: Tests and implementation for `RRule` and `Summary`** — e.g. weekly MO..FR at
  09:00 and 13:00 in Europe/Moscow: `Summary("en")` = `"Every weekday at 09:00 and 13:00 (Europe/Moscow)"`,
  `Summary("ru")` = `"По будням в 09:00 и 13:00 (Europe/Moscow)"`; daily interval 1 →
  `"Every day at 09:00 (UTC)"` / `"Каждый день в 09:00 (UTC)"`; interval 3 → `"Every 3 days …"` /
  `"Каждые 3 дня …"` (Russian plural forms 1/2-4/5+); weekly → `"Every week on Mon, Wed …"` /
  `"Каждую неделю: пн, ср …"`; monthly `[1,-1]` → `"Every month on day 1 and the last day …"` /
  `"Каждый месяц: 1-го и в последний день …"`; nth → `"Every month on the last Friday …"` /
  `"Каждый месяц в последнюю пятницу …"`; with until → suffix `", until 2027-01-31"` /
  `", до 2027-01-31"`. RRule: `"DTSTART;TZID=Europe/Moscow:20261203T090000\nRRULE:FREQ=WEEKLY;INTERVAL=1;BYDAY=MO,TU,WE,TH,FR;BYHOUR=9,13;BYMINUTE=0"`;
  times with different minutes → one RRULE line per distinct minute; until → `;UNTIL=20270131T235959Z`
  computed in the zone.
- [ ] **Step 6: Commit** `feat(server): recurrence schedules`.

### Task 2 (lane B): Model, storage and the mutation hook

**Files:** Modify `server/todo.go`, `server/store.go`, `server/ops.go`, `server/history.go`; create `server/series.go` (types only in this task).

**Interfaces — Produces:**

```go
// todo.go
type Todo struct { …; SeriesID string `json:"series_id,omitempty"`; OccurrenceAt int64 `json:"occurrence_at,omitempty"` }
type ChannelTodos struct { Rev int64; Todos []*Todo; Series []*Series `json:"series,omitempty"` }
func (c *ChannelTodos) FindSeries(id string) (*Series, int)

// series.go
type Series struct { /* fields of the spec, json tags as in the spec */ }
func (s *Series) Clone() *Series        // deep copy (slices of the schedule too)
func sameSeriesContent(a, b *Series) bool // equal ignoring Revision, UpdateAt, UpdatedBy and the bookkeeping fields
const MaxSeriesPerChannel = 100

// store.go
type seriesIndexEntry struct { NextAt int64 `json:"next_at"`; Rev int64 `json:"rev"` }
func (s *Store) GetSeriesIndex() (map[string]seriesIndexEntry, error)
func (s *Store) LowerSeriesIndex(channelID string, nextAt int64) error           // no-op when nextAt == 0 or not lower
func (s *Store) SetSeriesIndex(channelID string, list *ChannelTodos) error       // from the stored list, only if list.Rev > entry.Rev

// ops.go: apply gets an optional hook, run inside the CAS loop after the operations and before
// the open-count check; it may call ch.create and change list.Series.
type applyHook func(ch *change) error
func (s *Service) apply(actorID string, channel *model.Channel, ops []*preparedOp, hook applyHook) (*change, error)
// change gains: seriesChanged bool (the hook changed list.Series), and bumpRevisions treats it as a change.
// preparedOp gains: seriesID string; occurrenceAt int64 (copied into the created todo).
```

- [ ] **Step 1: Tests** (`server/series_test.go`): an old stored value without `series` loads with
  `Series == nil` and round-trips; `apply` with a hook that only changes `list.Series` stores a new
  channel revision (not `unchanged`); a hook error stores nothing; `SetSeriesIndex` ignores a list
  whose `Rev` is not newer than the entry's; `LowerSeriesIndex` never raises; created todo from a
  preparedOp with `seriesID` carries `series_id`/`occurrence_at` and the history `created` entry
  lists both.
- [ ] **Step 2: Implement** the fields, `FindSeries`, index functions (CAS loop like
  `UpdateAssignments`, key `rec_idx`, value `{"rev": n, "channels": {...}}`), the hook parameter
  (all existing callers pass `nil`), history fields.
- [ ] **Step 3: Commit** `feat(server): series storage and apply hook`.

### Task 3 (lane B): Series service and REST endpoints

**Files:** Modify `server/series.go`, `server/http.go`, `server/service.go` (`ListResponse.SeriesCount`, `Find` with `series_id`), `server/errors.go` (codes), `server/effects.go` (`publishSeriesChanged`).

**Interfaces — Produces:**

```go
type SeriesView struct {
    *Series
    CanDelete        bool    `json:"can_delete"`
    RRule            string  `json:"rrule"`
    Summary          string  `json:"summary"`
    Next             []int64 `json:"next"`
    ActiveInstanceID string  `json:"active_instance_id,omitempty"`
}
type CreateSeriesRequest struct { Message string; Description string; AssigneeID string; AutoComplete bool; Schedule Schedule; Paused bool; CreatorID string } // json snake_case
type UpdateSeriesRequest struct { Message, Description, AssigneeID *string; AutoComplete *bool; Schedule *Schedule; ExpectedRevision *int64 }
func (s *Service) ListSeries(userID, channelID string) (*SeriesListResponse, error)
func (s *Service) GetSeries(userID, channelID, seriesID string) (*SeriesView, error)
func (s *Service) CreateSeries(userID, channelID string, req CreateSeriesRequest) (*SeriesView, error)
func (s *Service) UpdateSeries(userID, channelID, seriesID string, req UpdateSeriesRequest) (*SeriesView, error)
func (s *Service) SetSeriesPaused(userID, channelID, seriesID string, paused bool, expected ...int64) (*SeriesView, error)
func (s *Service) RunSeries(userID, channelID, seriesID string) (*TodoView, error)
func (s *Service) DeleteSeries(userID, channelID, seriesID string, expected ...int64) error
func (s *Service) PreviewSchedule(userID string, sch Schedule, count int) (*PreviewResponse, error)
const WSEventRecurringChanged = "recurring_changed"
const codeTooManySeries = "too_many_series"; codePreviousActive = "previous_active"
```

- [ ] **Step 1: Tests** (`server/series_test.go`, fake API of `fake_api_test.go`): create (defaults
  from the user's timezone, normalized schedule, `next_at` = first occurrence after now, index
  lowered, `recurring_changed` published, 201 through HTTP); validation 400s; 101st series → 409
  `too_many_series`; reader without write → 403; non-member channel → 404; person passing another
  `creator_id` → 403, bot → ok with `created_via`; PATCH template keeps `next_at`, PATCH schedule
  recomputes it, stale `expected_revision` → 409 `revision_mismatch`, empty PATCH → no revision
  bump; pause → `next_at` 0, resume → from now; delete permissions (creator, via-bot, moderator,
  other member 403) and instances stay; run → instance with `series_id`, second run while it is
  active → 409 `previous_active` with `todo`; `GET ?series_id=`; `series_count` in the list;
  preview returns 5 instants and a summary in the user's locale; unknown body field → 400;
  Idempotency-Key replay of create returns the same series.
- [ ] **Step 2: Implement** service methods using `apply(..., hook)` for every series write (the
  hook validates `expected_revision`, edits `list.Series`, sets `ch.seriesChanged`), lowering the
  index before and setting it after; `RunSeries` prepares a create op with `seriesID` and the
  series template, actor = the user, and checks `previous_active` inside the hook.
- [ ] **Step 3: Routes** in `newRouter` (exact paths of the spec §3) and handlers in the style of
  the existing ones (`decode`, `revisionBody`, `respond`).
- [ ] **Step 4: Commit** `feat(server): recurring series API`.

### Task 4 (lane B): Scheduler

**Files:** Create `server/scheduler.go`, `server/scheduler_test.go`; modify `server/plugin.go`, `server/notify.go`, `server/i18n.go`, `server/effects.go`.

**Interfaces — Produces:**

```go
type Scheduler struct { api MattermostAPI; store *Store; service *Service; lastSweep int64 }
func NewScheduler(api MattermostAPI, store *Store, service *Service) *Scheduler
func (sc *Scheduler) Tick()                    // reads service.now(); never panics (recover + log)
func (sc *Scheduler) fire(channelID, seriesID string, now int64) error
const noticeRecurring = "recurring" // dm.recurring in i18n.go, en + ru
```

- [ ] **Step 1: Tests** (`server/scheduler_test.go`, fake clock via `service.now`): due series
  creates one instance (bot as actor in history, `series_id`, `occurrence_at` = occurrence),
  `next_at` advances, index set; tick twice at the same time → still one instance; server "down"
  for 3 days → one instance for the latest occurrence; previous instance active → skip with
  `previous_active`, bookkeeping updated, no revision bump of the series; channel with 1000 active
  todos → skip `too_many_todos`; archived channel → skip `channel_archived`; assignee left the
  channel → instance unassigned; paused series not fired; series deleted between index read and
  fire → nothing; a list over 4 MiB → skip `error`; assignee gets `dm.recurring` even when
  assignee == creator; `recurring_changed` and `todos_changed` published; hourly sweep re-reads
  every indexed channel and fixes a too-late entry; `until` passed → `next_at` 0 and entry removed.
- [ ] **Step 2: Implement** `Tick`/`fire` per spec §2; `collectNotices` sends `noticeRecurring`
  instead of `noticeAssigned` for created todos with `SeriesID` and does not skip the creator.
- [ ] **Step 3: Wire** in `plugin.go`: `cluster.Schedule(p.API, "recurring", cluster.MakeWaitForRoundedInterval(time.Minute), p.scheduler.Tick)`;
  `OnDeactivate` closes the job; `import _ "time/tzdata"` in `schedule.go` or `plugin.go`.
- [ ] **Step 4: Commit** `feat(server): scheduler for recurring todos`.

### Task 5 (lane B): Docs and version

- [ ] Document in `docs/DESIGN.md`: data model (Series, Schedule, new Todo fields), storage
  (`series` in `ch_`, `rec_idx`), the endpoints table, events, notifications, the scheduler.
- [ ] `plugin.json` and the webapp version → `0.4.0`; README feature list.
- [ ] Commit `docs: recurring todos`.

### Task 6 (lane C): Webapp

**Files:** see the File Structure table, lane C.

**Interfaces — Produces (TypeScript):**

```ts
export type Freq = 'daily' | 'weekly' | 'monthly';
export type Weekday = 'MO' | 'TU' | 'WE' | 'TH' | 'FR' | 'SA' | 'SU';
export interface Schedule { freq: Freq; interval: number; weekdays?: Weekday[]; month_days?: number[]; month_nth?: {ordinal: number; weekday: Weekday}; times: string[]; timezone: string; start: string; until?: string }
export interface Series { id: string; channel_id: string; message: string; description?: string; assignee_id?: string; auto_complete?: boolean; schedule: Schedule; paused?: boolean; creator_id: string; created_via?: string; create_at: number; update_at: number; revision: number; next_at?: number; last_at?: number; last_todo_id?: string; last_skipped_at?: number; last_skip_reason?: string; can_delete: boolean; rrule: string; summary: string; next: number[]; active_instance_id?: string }
export interface SeriesInput { message: string; description?: string; assignee_id?: string; auto_complete?: boolean; schedule: Schedule }
export interface SchedulePreview { schedule: Schedule; rrule: string; summary: string; next: number[] }
// Todo gains series_id?: string; occurrence_at?: number. TodoListResponse gains series_count: number.
// ApiClient gains: listSeries(channelId), createSeries(channelId, input), updateSeries(channelId, id, input & {expected_revision?}),
// pauseSeries / resumeSeries(channelId, id, expectedRevision?), runSeries(channelId, id), deleteSeries(channelId, id), previewSchedule(schedule, count?)
```

- [ ] **Step 1: Client + state** — client methods with tests in `client.test.ts` (URLs, methods,
  bodies, CSRF header); reducer slice `recurring: Record<channelId, {series, loaded, loading, error, shown}>`
  and `recurringForm: {open, seriesId}` with tests.
- [ ] **Step 2: `AddButton`** — split button: main part dispatches `openAddForm()`, `▾` toggles a
  menu with "Add recurring todo…" (closes on Escape/outside click; keyboard accessible). Tests.
- [ ] **Step 3: `RecurringForm`** — fields of spec §4; default timezone: the current user's
  Mattermost timezone (`useAutomaticTimezone ? automaticTimezone : manualTimezone`), else
  `Intl.DateTimeFormat().resolvedOptions().timeZone`; preview via `previewSchedule`, debounced
  400 ms, shows summary + next occurrences formatted in the viewer's locale or the error text;
  submit creates or (with `seriesId`) PATCHes with `expected_revision`; same in-flight and
  mounted guards as `AddTodoForm`. Tests: each freq renders its controls, toggling weekdays,
  adding/removing times, preview shown, validation error shown, submit payloads.
- [ ] **Step 4: `RecurringSection`** — toggle button "Show recurring (n)" / "Hide recurring"
  (n = `series_count`), loads on open, list items and menu actions (Edit opens the form with
  the series, Create now, Pause/Resume, Delete with confirmation like todos), skip warning
  text per `last_skip_reason`. Tests.
- [ ] **Step 5: `↻` mark in `TodoItem`** with tooltip = summary of the loaded series; click opens
  the section and highlights the series. WS handler `custom_<pluginId>_recurring_changed`
  refreshes the section if shown and the channel list's `series_count`. i18n keys en+ru. Tests.
- [ ] **Step 6: e2e** — in `e2e/ui.mjs`: open the menu, add a recurring todo (weekly, today),
  see it under "Show recurring", "Create now", see the instance with `↻`.
- [ ] **Step 7: Commit** `feat(webapp): recurring todos UI`.

### Task 7: Integration and review

- [ ] Merge lanes on `feat/recurring`; push `wip/recurring` to run CI; fix failures.
- [ ] Local multi-agent review pass (code-reviewer, silent-failure-hunter, pr-test-analyzer,
  type-design-analyzer, Codex review); fix accepted findings by class.
- [ ] Open the PR; follow the Codex review gate.
