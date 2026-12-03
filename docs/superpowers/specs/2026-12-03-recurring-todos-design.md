# Recurring todos (v0.4.0) — design

Status: approved by the owner on 2026-12-03 (in chat: the design below, sections 1–4, with the
owner's choices: skip while the previous instance is open; daily, weekly **and monthly**; several
times a day as a list of times; no subtasks in templates yet).

## Goals

- A channel member can set up a **series**: a todo template plus a schedule. When an occurrence
  comes, the server creates an ordinary todo (an **instance**) in the channel's active list.
- Schedules: every N days; every N weeks on chosen weekdays; every N months on chosen days of the
  month or on the Nth weekday of the month; each at one or more times of day; in a time zone;
  from a start date, optionally until an end date.
- People see the series below the channel list ("Show recurring"), and can edit, pause, resume,
  run now and delete them. Agents get a separate REST resource for series.

Out of scope (later): subtasks in templates, series operations in `/batch`, a `/todo recurring`
command, "end after N occurrences", a history of series changes.

The model follows established practice: the recurrence rule is a subset of iCalendar RRULE
(RFC 5545) — the same one Google Calendar's "Custom recurrence", Outlook and Microsoft To Do
offer — and series/instances work like Jira's or Asana's recurring tasks: a template that creates
a new item when it is due.

## 1. Data model

### Schedule

```go
type Schedule struct {
    Freq      string    `json:"freq"`                 // "daily" | "weekly" | "monthly"
    Interval  int       `json:"interval"`             // 1..99, default 1: every N days/weeks/months
    Weekdays  []string  `json:"weekdays,omitempty"`   // weekly: "MO".."SU", at least one
    MonthDays []int     `json:"month_days,omitempty"` // monthly by date: 1..31 or -1 (last day)
    MonthNth  *MonthNth `json:"month_nth,omitempty"`  // monthly by weekday
    Times     []string  `json:"times"`                // "HH:MM" 24h, 1..24 of them
    Timezone  string    `json:"timezone"`             // IANA name
    Start     string    `json:"start"`                // "YYYY-MM-DD" in Timezone
    Until     string    `json:"until,omitempty"`      // "YYYY-MM-DD" in Timezone, inclusive
}

type MonthNth struct {
    Ordinal int    `json:"ordinal"` // 1..4, or -1 for the last one
    Weekday string `json:"weekday"` // "MO".."SU"
}
```

Validation (400 with a message naming the field):

- `freq` is required and known; `interval` 0 or absent means 1, otherwise 1..99.
- `weekdays` only with `weekly`, and required there; `month_days`/`month_nth` only with
  `monthly`, exactly one of them there. Weekday codes are upper case. Lists are deduplicated and
  sorted (weekdays Monday first; month days ascending with -1 last; times ascending).
- `times`: 1..24 valid `HH:MM` values, `00:00`..`23:59`.
- `timezone`: loadable by `time.LoadLocation` (the binary embeds `time/tzdata`, so it does not
  depend on the host's zoneinfo). Empty means the creator's Mattermost timezone
  (`User.GetPreferredTimezone()`), or `UTC` if they have none.
- `start`: a valid date; empty means today in `timezone`. `until`: a valid date, not before
  `start`.

The normalized schedule is what is stored and returned.

### Occurrences

A **day matches** when it is on or after `start`, on or before `until` (if set), and:

- `daily`: the number of days since `start` is a multiple of `interval`;
- `weekly`: its weekday is in `weekdays`, and the number of weeks between the Monday of
  `start`'s week and the Monday of its week is a multiple of `interval` (RRULE `WKST=MO`);
- `monthly`: the number of months between `start`'s month and its month is a multiple of
  `interval`, and either its day of month is in `month_days` (`-1` = the last day of the month;
  29, 30, 31 do not occur in months without them, as in RFC 5545) or it is the `month_nth`
  weekday of its month (`-1` = the last such weekday).

Each matching day has one occurrence per entry of `times`, at that wall-clock time in `timezone`.
A wall-clock time that does not exist on that day (skipped by a DST change) is moved forward by
the length of the gap (02:30 on a spring-forward night becomes 03:30), as RFC 5545 prescribes; a
time that occurs twice (fall back) means the first of the two.

The API also returns the schedule as an RRULE string for reference, e.g.
`FREQ=WEEKLY;INTERVAL=1;BYDAY=MO,WE,FR;BYHOUR=9,13;BYMINUTE=0` (with `DTSTART;TZID=…` and
`UNTIL` lines). For times with different minutes, RRULE would multiply hours by minutes, so the
string lists one `RRULE` per distinct minute; it is informational and never parsed back.

### Series

```go
type Series struct {
    ID           string   `json:"id"`
    ChannelID    string   `json:"channel_id"`
    // Template of the instances.
    Message      string   `json:"message"`               // 1..4000 chars
    Description  string   `json:"description,omitempty"` // 0..16000 chars
    AssigneeID   string   `json:"assignee_id,omitempty"`
    AutoComplete bool     `json:"auto_complete,omitempty"`
    Schedule     Schedule `json:"schedule"`
    Paused       bool     `json:"paused,omitempty"`
    CreatorID    string   `json:"creator_id"`
    CreatedVia   string   `json:"created_via,omitempty"` // the bot that created it for CreatorID
    CreateAt     int64    `json:"create_at"`
    UpdateAt     int64    `json:"update_at"`
    UpdatedBy    string   `json:"updated_by,omitempty"`
    Revision     int64    `json:"revision"` // +1 on every change of the fields above

    // Scheduler bookkeeping: not part of the revision, so a tick never breaks an edit's
    // expected_revision (as comment_count does not for todos).
    NextAt         int64  `json:"next_at,omitempty"`          // ms; 0 = paused or no occurrence left
    LastAt         int64  `json:"last_at,omitempty"`          // the last occurrence handled (created or skipped)
    LastTodoID     string `json:"last_todo_id,omitempty"`     // the last instance created
    LastSkippedAt  int64  `json:"last_skipped_at,omitempty"`  // the last occurrence skipped
    LastSkipReason string `json:"last_skip_reason,omitempty"` // see Firing
}
```

`Todo` gains:

| field           | type   | notes |
|-----------------|--------|-------|
| `series_id`     | string | the series that created this todo; set only by the scheduler and `run` |
| `occurrence_at` | int64  | ms, the occurrence the instance is for |

Both are recorded in the `created` history entry. Instances are ordinary todos in every other
respect: they can be edited, assigned, closed, deleted, made subtasks; deleting a series leaves
them as they are (their `series_id` then names a series that no longer exists).

### Storage

- Series live in the channel's list value: `ch_<channelID>` becomes
  `{"rev": n, "todos": [...], "series": [...]}`, at most **100 series per channel** (409
  `too_many_series`). Creating an instance and advancing its series is then **one**
  compare-and-set write: an occurrence can never produce two instances, whichever node or retry
  runs it. Old values without `series` need no migration.
- `rec_idx` — JSON `{"rev": n, "channels": {"<channel id>": {"next_at": ms, "rev": channel rev, "idle_since": ms}}}`,
  the earliest `next_at` of the channel's series. It is a hint for the scheduler, never the truth:
  - before a write that may make a series due earlier (create, edit, resume), the entry is
    **lowered** to the new `next_at` (never raised; an idle entry is idle no more), so the
    scheduler never sleeps past it;
  - after every write of a channel's series (by a request or the scheduler), the entry is **set**
    from the stored list — earliest `next_at` of the series — unless the entry already describes
    a newer revision of the list, so a slow writer can never overwrite a newer state with an
    older one;
  - when nothing is due the entry is not removed but marked **idle** (`next_at` 0,
    `idle_since`), and removed only by a set after a day idle. A writer that read the list
    before another one lowered the entry could otherwise remove the channel the other is about
    to give a series, and if the other's own set then failed, nothing would ever read the
    channel again. Removal and lowering are decided in the same compare-and-set of `rec_idx`,
    and no write of a series lasts a day;
  - an entry that is too early costs one wasted read; the scheduler then corrects it.
  - Once an hour the scheduler re-reads every channel in the index (idle ones included) and
    resets its entry, which repairs an entry left too late by a crash or a failed set: an
    occurrence is then at most an hour late, and created by the catch-up rule.

## 2. Scheduler

- Started in `OnActivate` with `pluginapi/cluster.Schedule("recurring", MakeWaitForRoundedInterval(time.Minute), tick)`;
  stopped in `OnDeactivate`. In a cluster only one node runs a tick at a time.
- A tick reads `rec_idx` and, for every channel whose entry is due (`next_at <= now`), fires its
  due series one at a time (each in its own write, so one failing series does not hold back the
  others). Instances appear within about a minute of their time.
- **Firing a series** — in one `UpdateChannelTodos` call, re-checking everything inside it:
  1. The series still exists, is not paused and `next_at <= now`; otherwise nothing is written.
  2. The occurrence is the **latest** occurrence `<= now`: occurrences missed while the server
     was down produce one instance, not one each. `next_at` becomes the first occurrence after
     `now` (0 if none is left); `last_at` the occurrence.
  3. The instance is **skipped** (no todo; `last_skipped_at`, `last_skip_reason` set) when:
     - `previous_active` — the series' `last_todo_id` is a todo of the channel that is still
       active;
     - `too_many_todos` — the channel already has 1000 active todos;
     - `channel_archived` — the channel is archived (checked before the write).
  4. Otherwise a todo is created through the same mutation core as `POST /todos` (validation,
     revisions, pruning, side effects): message, description, `auto_complete` from the template;
     `creator_id`/`created_via` from the series; `series_id`, `occurrence_at`; status `open`. The
     assignee is the template's, unless they can no longer be assigned todos in the channel (left
     it, deactivated): then the instance is unassigned and a warning is logged. The template is
     read inside the write, so an edit that lands meanwhile is in the instance; the assignee is
     checked before it (a server call), and the write starts over, at most three times, when
     the series' assignee changed in between. Every retry of the write decides steps 1-4 again.
  5. A write that fails for good (the list would exceed 4 MiB) is retried as a skip with reason
     `error`, so the series moves on instead of failing every minute; a skip only records the
     occurrence, so like a comment count it may grow a list already at its limit. A transient
     failure (store contention, KV error) leaves the series as it was for the next tick.
- The actor of an instance's creation (history, `updated_by`) is the plugin's bot. The assignee
  gets a DM of its own kind, sent even when the assignee is the series' creator (it is the
  reminder that the time has come): "Recurring todo for you in ~channel: > message".
- Times are minute-granular; the tick uses the server clock in UTC, so DST only matters through
  the occurrence rules above.

## 3. REST API

Same conventions as the todo endpoints: authentication, CSRF, `Idempotency-Key`, unknown fields
refused, error body and codes; `expected_revision` refers to the **series'** revision.

| Method & path | Body | Response |
|---|---|---|
| `GET /channels/{c}/recurring` | — | `{"channel_id", "series": [SeriesView], "can_write"}`, oldest first |
| `POST /channels/{c}/recurring` | `{"message", "description"?, "assignee_id"?, "auto_complete"?, "schedule", "paused"?, "creator_id"?}` | `201` SeriesView |
| `GET /channels/{c}/recurring/{s}` | — | SeriesView |
| `PATCH /channels/{c}/recurring/{s}` | `{"message"?, "description"?, "assignee_id"?, "auto_complete"?, "schedule"?, "expected_revision"?}` | SeriesView |
| `POST /channels/{c}/recurring/{s}/pause` | `{"expected_revision"?}` or none | SeriesView |
| `POST /channels/{c}/recurring/{s}/resume` | `{"expected_revision"?}` or none | SeriesView |
| `POST /channels/{c}/recurring/{s}/run` | none | `201` Todo (the instance) |
| `DELETE /channels/{c}/recurring/{s}?expected_revision=n` | — | `204` |
| `POST /recurring/preview` | `{"schedule", "count"?}` | `{"schedule", "rrule", "summary", "next": [ms…]}` |
| `GET /channels/{c}/todos?series_id=…` | — | the channel list shape, the series' instances, any status |

- `SeriesView` = Series plus `"can_delete"`, `"rrule"`, `"summary"` (the schedule in words, in
  the requesting user's language: "Every weekday at 09:00 and 13:00 (Europe/Moscow)") and
  `"next"` (up to 3 occurrences starting at `next_at`; empty when paused or finished) and `"active_instance_id"` (`last_todo_id` if that todo is still
  active, else absent).
- `PATCH` with `schedule` replaces the whole schedule and recomputes `next_at` from now. A
  template change affects future instances only. `assignee_id: ""` clears the assignee. A
  `PATCH` without changes changes nothing (no revision, no event).
- `pause` sets `next_at` to 0; `resume` recomputes it from now (no catch-up of what was missed
  while paused). Pausing a paused series or resuming an active one changes nothing.
- `run` creates an instance now (`occurrence_at` = now) without touching `next_at`; it answers
  `409 previous_active` with the active instance as `todo` if the last one is still active, and
  the usual 409 if the channel is full.
- `preview` needs only authentication; `count` is 1..10, default 5. The webapp uses it for the
  live summary, so calendar rules exist in one place.
- `ListResponse` (the channel list) gains `"series_count": n`, for the "Show recurring (n)" button.
- Permissions are those of todos: reading needs read permission; create, edit, pause, resume and
  run need write permission; delete needs write permission and being the series' creator, the bot
  that created it for them, or a moderator (any member in a DM/GM). `creator_id` on create: bots
  only, for a member with write permission (as `checkOnBehalf`). The assignee must be assignable,
  as for todos.
- New codes: `too_many_series` (409), `previous_active` (409).

WebSocket: `recurring_changed` to the channel members, `{"channel_id", "channel_revision",
"series_ids", "deleted_ids"}` (comma-separated), after every change of a channel's series,
including the scheduler's bookkeeping. Instances themselves produce the usual `todos_changed`
and `assigned_changed`.

## 4. Webapp

- The header's `+ Add todo` becomes a split button: the main part opens the usual form; the `▾`
  part opens a menu with "Add recurring todo…".
- The recurring form (an inline panel like the add form, also used to edit a series): message,
  description, assignee, and the schedule:
  - "Repeat every [1] [day | week | month]";
  - week: weekday toggles `Mo Tu We Th Fr Sa Su` (Monday first; default: today's weekday);
  - month: "[On day N | On the last day]" or "[First…Last] [weekday]";
  - times as chips `09:00 ×` plus "+ Add time" (`<input type="time">`), default 09:00;
  - time zone (default the user's Mattermost timezone, else the browser's), start date (default
    today), optional end date;
  - under it a live summary from `/recurring/preview`, debounced: the text and the next
    occurrences in the viewer's local time, or the server's validation message.
- At the bottom of the Channel tab: "Show recurring (n)" / "Hide recurring", hidden when n is 0
  and the user cannot write. The section lists the channel's series, each with: the message's
  first line, the summary, "Next: …" or "Paused" or "Finished", a warning when the last
  occurrence was skipped ("Skipped Thu 09:00: the previous one is still open"), the assignee
  chip, and a menu: Edit, Create now, Pause / Resume, Delete (if `can_delete`). The section
  reloads on `recurring_changed`.
- An instance shows a `↻` mark next to its status chip; its tooltip is the series' summary when
  the series is loaded; a click opens the recurring section and highlights the series.
- UI strings in English and Russian.

## Testing

- `schedule_test.go`: validation and normalization; occurrences for each `freq` with intervals,
  start/until boundaries, month day 31 and -1, last weekday, DST gaps and overlaps
  (Europe/Moscow has none, America/New_York and Europe/Berlin have both), multiple times a day,
  latest-occurrence-before and next-after; RRULE strings; summaries in both languages.
- Server: series CRUD with permissions, expected_revision, idempotency; firing: create, skip
  previous_active / too_many_todos / archived, catch-up yields one instance, two concurrent fires
  produce one instance, unassignable assignee, failure turned into a skip, index lowered before
  and set after by revision, hourly re-read; `run`; `?series_id=`; notifications.
- Webapp: split button and menu, the form (each freq, times chips, preview states, edit), the
  recurring section (counts, actions, skip warning), the `↻` mark; client methods.
- E2E: create a series in the UI, `run` it, see the instance with `↻` in the list.
