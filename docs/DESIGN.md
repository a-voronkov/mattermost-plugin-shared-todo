# Shared Todo — design

Based on [mattermost-plugin-todo](https://github.com/mattermost-community/mattermost-plugin-todo),
but todos are **shared per channel** instead of personal:

- Every channel, private channel, DM and group DM has its own todo list. Every
  member of the channel sees the same list and the same statuses.
- A todo can be assigned to one member of the channel — a person or a bot — or to nobody.
- Todos have a status: open (planned), in progress, blocked (with a reason), done or
  cancelled. Closed todos (done, cancelled) are kept and can be shown and reopened.
- Agents (bots with their own tokens) use the same REST API as the web app, with batches,
  idempotent retries, optimistic concurrency and a per-todo history.

The plugin is released as **two bundles built from one source tree**:

| Bundle | Mattermost | Host React | JSX transform | `min_server_version` |
|---|---|---|---|---|
| `…-mm12.tar.gz` | 12.0+ | 19 | automatic, `react/jsx-runtime` → host `window.ReactJSXRuntime` | `12.0.0` |
| `…-mm11.tar.gz` | 11.x (tested target: 11.3.0) | 18 | classic, `React.createElement` (MM 11 does not export `ReactJSXRuntime`) | `11.0.0` |

The server binary is identical in both bundles; only the webapp bundle and the
manifest's `min_server_version` differ. Both have the same plugin id, so a server
runs exactly one of them.

Plugin id: `com.github.a-voronkov.shared-todo`. Slash command: `/todo`.

## Data model

```go
type Todo struct {
    ID            string `json:"id"`
    ChannelID     string `json:"channel_id"`
    ParentID      string `json:"parent_id,omitempty"`   // "" = root todo; else a todo of the same channel
    Message       string `json:"message"`               // markdown, 1..4000 chars
    Description   string `json:"description,omitempty"` // markdown, 0..16000 chars
    PostID        string `json:"post_id,omitempty"`     // post the todo was created from
    PostPermalink string `json:"post_permalink,omitempty"`
    ReplyToThread bool   `json:"reply_to_thread,omitempty"` // bot replies in the post's thread on changes
    CreatorID     string `json:"creator_id"`            // who the todo is from
    CreatedVia    string `json:"created_via,omitempty"` // the bot that created it for CreatorID, if any
    AssigneeID    string `json:"assignee_id,omitempty"` // "" = unassigned
    Status        string `json:"status"`                // "open" | "in_progress" | "blocked" | "done" | "cancelled"
    AutoComplete  bool   `json:"auto_complete,omitempty"`  // complete when all subtasks are done
    AutoCompleted bool   `json:"auto_completed,omitempty"` // was completed by AutoComplete, not by a person
    BlockedReason string `json:"blocked_reason,omitempty"` // required when blocked, 1..1000 chars
    Result        string `json:"result,omitempty"`         // outcome or a link to it, 0..4000 chars
    ExternalRef   string `json:"external_ref,omitempty"`   // caller's id, unique in the channel, 0..256 chars
    CreateAt      int64  `json:"create_at"`                // ms
    UpdateAt      int64  `json:"update_at"`
    CompletedAt   int64  `json:"completed_at,omitempty"`   // when it was closed (done or cancelled)
    CompletedBy   string `json:"completed_by,omitempty"`
    Revision      int64  `json:"revision"`                 // +1 on every change, automatic ones included
    UpdatedBy     string `json:"updated_by,omitempty"`     // actor of the last change
    CommentCount  int    `json:"comment_count,omitempty"`  // number of comments; not part of the revision
    SeriesID      string `json:"series_id,omitempty"`      // the recurring series that created it
    OccurrenceAt  int64  `json:"occurrence_at,omitempty"`  // ms, the occurrence it was created for
}

type Comment struct {
    ID         string `json:"id"`
    TodoID     string `json:"todo_id"`
    UserID     string `json:"user_id"`               // the author
    CreatedVia string `json:"created_via,omitempty"` // the bot that wrote it for UserID, if any
    Message    string `json:"message"`               // markdown, 1..4000 chars
    CreateAt   int64  `json:"create_at"`
}
```

### Creator and bots acting for people

`creator_id` is the user who created the todo. A bot (an agent) may create a todo **for**
someone: it passes `creator_id` on create (and `author_id` on a comment). Then the todo's
creator is that user and `created_via` is the bot. Only bots may name another user, and the
user must be an active member of the channel who may change its todos (403 for a person
naming someone else or for a member who may only read, 400 for a non-member). The creator gets the creator's notifications (completed, cancelled, blocked);
both the creator and the bot may delete the todo. History records the bot as the actor of
the creation, with `creator_id` and `created_via` among its changes.

### Comments

A todo has up to 500 comments. Any member who may change the channel's todos may comment;
the author, the bot that wrote the comment for them, and channel admins may delete it.
Comments are never edited and send no notifications.

A comment does not change the todo: its `revision` and `update_at` stay, so an agent's
`expected_revision` is not broken by somebody's comment. The todo's `comment_count` (stored
in the channel list) does change, which gives the channel list its next revision and sends
`todos_changed` (with the todo's unchanged revision) and `assigned_changed` to its assignee.
These events are sent after every added or deleted comment, even when the count ends up as
it was (one comment added while another was deleted) or could not be updated: a client
showing a todo's comments reloads them on such an event, not only when `comment_count`
changes. Comments are deleted with their todo (also when it is pruned).

### Recurring todos

A **series** is a todo template (message, description, assignee, `auto_complete`) plus a
schedule. When an occurrence comes, the plugin's scheduler creates an ordinary todo from the
template — an **instance**, with `series_id` and `occurrence_at` — in the channel's active list.
Instances are edited, closed and deleted like any todo; deleting a series leaves them.

```go
type Schedule struct {
    Freq      string    `json:"freq"`                 // "daily" | "weekly" | "monthly"
    Interval  int       `json:"interval"`             // 1..99: every N days/weeks/months
    Weekdays  []string  `json:"weekdays,omitempty"`   // weekly: "MO".."SU", at least one
    MonthDays []int     `json:"month_days,omitempty"` // monthly by date: 1..31, -1 = last day
    MonthNth  *MonthNth `json:"month_nth,omitempty"`  // monthly: {"ordinal": 1..4 | -1, "weekday": "MO".."SU"}
    Times     []string  `json:"times"`                // "HH:MM", 1..24 of them
    Timezone  string    `json:"timezone"`             // IANA; default the creator's Mattermost time zone, else UTC
    Start     string    `json:"start"`                // "YYYY-MM-DD" in Timezone; default today
    Until     string    `json:"until,omitempty"`      // "YYYY-MM-DD" in Timezone, inclusive
}

type Series struct {
    ID, ChannelID, Message, Description, AssigneeID string
    AutoComplete, Paused                           bool
    Schedule                                       Schedule
    CreatorID, CreatedVia                          string // as for todos
    CreateAt, UpdateAt, Revision                   int64
    UpdatedBy                                      string
    // Scheduler bookkeeping, not part of the revision:
    NextAt         int64  // next occurrence to handle; 0 = paused or finished
    LastAt         int64  // last occurrence handled
    LastTodoID     string // last instance created
    LastSkippedAt  int64  // last occurrence that created nothing ...
    LastSkipReason string // ... and why: previous_active | too_many_todos | channel_archived | error
}
```

The rule is the RRULE subset of RFC 5545 that calendar apps offer: `daily` counts days from
`start`; `weekly` counts weeks from the Monday of `start`'s week (`WKST=MO`); `monthly` counts
months from `start`'s month, and days 29–31 do not occur in months without them (`-1` is the last
day). Each matching day occurs at every entry of `times`, wall clock in `timezone`; a time skipped
by a DST change moves forward by the gap, a time that occurs twice means the first one.

The scheduler (a `pluginapi/cluster` job, once a minute, one node of a cluster) fires each due
series in one write of the channel list: it takes the **latest** occurrence that has come (a
downtime yields one instance, not one per missed occurrence), moves `next_at` past now, and
creates the instance — unless the series' previous instance is still active, the channel has 1000
active todos or is archived; then the occurrence is skipped and recorded. An assignee who can no
longer be assigned todos in the channel is left out of the instance. Because the series is stored
in the channel's list, an occurrence never yields two instances. The plugin's bot is the actor
of an instance's creation; its creator is the series' creator.

### Statuses

*Active* statuses are `open`, `in_progress` and `blocked`; *closed* ones are `done` and
`cancelled`. Active todos are what the list shows by default, what "Assigned to me", the
daily summary and `/todo mine` contain, and what the limit of 1000 open todos per channel
counts. Closed todos are what the "Completed" tab, `status=closed` and `include_done=true`
show, what `done_count` counts and what `MaxDoneTodosPerChannel` prunes. `blocked_reason` is required for
`blocked` and cleared by any other status.

### Revisions

Every stored change of a todo gives it the next `revision` (a created todo has revision 1),
sets `update_at` and `updated_by` — also when the change was automatic (a parent completed
by `auto_complete`, subtasks moved up after a delete). Every write of a channel's list gives
the list the next channel revision (`revision` in list responses, `channel_revision` in
events). Todos stored before revisions existed have revision 0.

### Subtasks

Todos of a channel form trees through `parent_id`:

- A parent is always a todo of the same channel; no cycles; at most 10 levels
  (a root todo is level 1).
- **Cancelled subtasks do not count**: not in `subtask_count`/`subtask_done_count`, and
  not for `auto_complete`.
- `auto_complete` ("Close when all subtasks are done") is a per-todo flag. When it is
  set and the todo has at least one subtask that is not cancelled:
  - the todo completes automatically as soon as all its counted direct subtasks are done
    (`completed_by` = the user whose action finished the last subtask,
    `auto_completed` = true); this cascades up the tree; an `in_progress` or `blocked`
    parent completes like an `open` one;
  - an auto-completed todo reopens automatically when one of its counted subtasks becomes
    active again (reopened, added, moved under it); this also cascades up;
  - a todo whose subtasks are all cancelled is left as it is, a todo completed by a person
    is never reopened automatically, and a cancelled todo is never changed automatically;
  - turning the flag on applies it at once (all subtasks done → completes now);
    turning it off keeps the current status and clears `auto_completed`.
- Deleting a todo moves its subtasks up to its parent (they are not deleted).
- Moving a todo (`set_parent`) re-evaluates both the old and the new parent.
- Closed todos that are still part of a tree in use (they have subtasks, or their parent
  is active) are never pruned by `MaxDoneTodosPerChannel`.

### Storage (plugin KV store)

- `ch_<channelID>` — JSON `{"rev": n, "todos": [Todo…]}`, every todo of the channel. Active
  todos newest first; closed todos are kept up to the `MaxDoneTodosPerChannel` setting
  (oldest closed are pruned). Updated with `KVCompareAndSet` and retries, at most 4 MiB.
- `asg_<userID>` — JSON `{"rev": n, "refs": [{"channel_id","todo_id"}…]}`, an index of the
  active todos assigned to the user, for "Assigned to me" and the daily summary. Readers
  resolve each ref against `ch_<channelID>` and drop stale ones. On each channel list load,
  the viewer's index for that channel is reconciled against its authoritative list: missing
  refs from failed mutation-side syncs are restored, stale/duplicate refs removed, and other
  channels and users left untouched. This costs one extra KV read on the healthy path and
  writes only when refs differ (CAS with fresh index and channel reads on retry). A repair
  notifies the viewer's "Assigned to me" view; it sends no DMs or todo-change events. A repair
  failure is logged but does not fail the channel list; the next load retries. There is no
  process-local repair queue to lose on restart. Until the affected user loads that channel,
  a missing ref can still be absent from "Assigned to me" and the daily summary.
- The channel's recurring series are in the same value, `"series": [Series…]`, at most 100.
- `rec_idx` — JSON `{"rev": n, "channels": {"<channel id>": {"next_at": ms, "rev": n, "idle_since": ms}}}`,
  the scheduler's hint: the earliest `next_at` per channel, from the channel list revision `rev`.
  A write that may make a series due earlier first lowers the entry (never raises it); after
  every write of a channel's series the entry is set from the stored list, unless it already
  describes a newer revision. A channel with nothing due keeps an idle entry (`next_at` 0) for a
  day before it is removed, so a stale writer can never remove a channel another write is about
  to give a series. An entry too early costs one read; once an hour the scheduler re-reads every
  indexed channel, repairing an entry left late by a request that died midway or a failed set.
- `cmt_<todoID>` — JSON `{"channel_id", "comments": [Comment…]}`, oldest first, at most 500
  comments and 2 MiB.
  Kept apart from `ch_<channelID>` so that the list, read and written whole by every change,
  does not grow with comments; the list holds only `comment_count`. A comment is stored
  first and its count after: a count that a failure left behind is repaired the next time
  the comments are read.
- `hist_<todoID>` — JSON `{"channel_id", "entries": [HistoryEntry…]}`, at most 200 entries
  (oldest dropped). It expires 30 days after the todo is deleted or pruned.
- `idem_<hash>` — the state of an `Idempotency-Key` (see below), expires after 24 hours.
- `reminder_<userID>`, `reminder_enabled_<userID>` — daily summary bookkeeping (as upstream).

## Permissions

All checks are server-side, per request, for the user in `Mattermost-User-ID` — a person's
session or a bot's access token alike.

- **Read** a channel's list, a tree, a todo's history: `HasPermissionToChannel(user, channel, read_channel)`.
- **Write** (create, edit, assign, set status, move): read permission **and**
  `create_post` in the channel, and the channel is not archived.
- **Delete**: write permission **and** one of: the user is the todo's creator, or the bot
  that created it for them (`created_via`); the channel is a DM/GM; the user is a channel
  admin or system admin (`manage_channel_roles` in the channel or `manage_system`).
- **Comments**: reading them needs read permission; adding one, write permission; deleting
  one, write permission and being its author, the bot that wrote it for them, or a channel
  admin (as for deleting todos, any member of a DM/GM).
- **Acting for someone** (`creator_id` on create, `author_id` on a comment): only bots, for
  an active member of the channel who has write permission in it.
- **Assignee** must be a current member of the channel and not deactivated: a person or a
  bot, except the plugin's own bot `shared-todo`.

## REST API

Base: `/plugins/com.github.a-voronkov.shared-todo/api/v1`. All requests are
authenticated by Mattermost (`Mattermost-User-ID` header); the webapp must send
`X-Requested-With: XMLHttpRequest` and the CSRF header (`X-CSRF-Token` from the
`MMCSRF` cookie) on non-GET requests. Bots call it with `Authorization: Bearer <token>`.

**Errors**: non-2xx with body
`{"error": "<message>", "code"?: "<code>", "operation"?: <index>, "todo"?: Todo}`.
Statuses: 400 bad input (including an unknown field in the body: a misspelled
`expected_revision` must not silently turn the check off), 401 no `Mattermost-User-ID`,
403 no permission, 404 unknown channel/todo (also for a channel the user cannot read, so
its existence is not revealed), 409 a conflict (see codes; also: too many open todos, the
channel's stored list would exceed 4 MiB), 422 an `Idempotency-Key` reused for a different
request, 500 otherwise (also when a lookup of a user, membership or post failed, as opposed
to finding nothing). Codes:

| `code` | Status | Meaning |
|---|---|---|
| `revision_mismatch` | 409 | `expected_revision` is not the todo's revision; `todo` is the current todo |
| `external_ref_exists` | 409 | a stored todo of the channel has this `external_ref`; `todo` is that todo |
| `idempotency_key_reused` | 422 | the key was used with a different body or query |
| `in_progress` | 409 | a request with the same key is still running |
| `busy` | 409 | concurrent writers kept winning the race; nothing changed, retry the same request |
| `too_many_comments` | 409 | the todo already has 500 comments |
| `too_many_series` | 409 | the channel already has 100 recurring series |
| `previous_active` | 409 | `run` of a series whose last instance is still active; `todo` is that instance |

A `revision_mismatch` about a series carries the stored series as `series` instead of `todo`.

`operation` is the index of the failing operation of a batch (absent elsewhere). The `todo`
of an error is always the todo as stored, never as the failed batch had changed it; two
operations of one batch giving the same `external_ref` are a 400.

Every todo in a response carries extra computed fields for the requesting user:
`"can_delete": bool`, `"subtask_count": n`, `"subtask_done_count": n`, and for a subtask
`"parent_message"`: the first line of its parent's message (at most 100 characters), to name
the parent where the subtask is shown out of its tree.

The list is flat; clients build the tree from `parent_id`. A todo whose parent is
not in the response (e.g. an active subtask of a closed parent while closed todos are
hidden) is shown at the top level.

**Pages.** The channel list, "Assigned to me" and comments take `limit` (1–1000) and
`offset` (0 or more) and answer with `total`, the number of units in the whole view; without
`limit` everything from `offset` on. The channel list is paginated only with `status`:

- `status=active` — a unit is a **tree**: a top-level active todo (one whose parent is not an
  active todo), newest first, followed by all its active descendants (depth-first, siblings
  oldest first). A page never cuts a tree, so building the tree from a page gives whole trees.
- `status=closed` — a unit is a closed todo, most recently closed first.

Clients that show "Show more" request offset 0 with a growing limit, so a list that changed
between two requests neither skips nor repeats todos. A limit past 1000 is read as
consecutive pages of 1000 (offsets 0, 1000, …), joined without repeats. `limit` or `offset` without `status`
is a 400; the legacy `include_done` form returns everything, without `total`.

Requests that ask for the state a todo already has (complete a done todo, reopen an
active one, set the current status, assign the current assignee, set the current parent,
a `PATCH` without any field) succeed and change nothing: no new revision, no events, no
notifications.

`assign` and `parent` require their field to be present: a missing or misspelled
field is a 400, never read as "unassign" or "make it a root todo".

### Optimistic concurrency

Every write of a todo accepts `expected_revision` (in the body; `?expected_revision=` for
`DELETE`; in a batch, per operation). If the todo's revision is no longer that one, nothing
is written and the answer is `409 revision_mismatch` with the current todo, so a caller
never overwrites a change it has not seen.

### Idempotency

Every `POST`, `PATCH` and `DELETE` honours an `Idempotency-Key` header (1–255 characters),
scoped to the user, method and path. A retry with the same key and the same body and query
gets the recorded response again, with the header `Idempotent-Replayed: true`, instead of
running twice. Successes are recorded for 24 hours. Errors are not: every error is answered
before anything is stored, and its cause may go away (the bot was added to the channel
meanwhile), so the retry runs again and the key is free for a different request. The same
key with a different request gets `422 idempotency_key_reused`; a retry while the first
request still runs gets `409 in_progress`. A request that has not finished after 5 minutes
is presumed dead and a retry takes its key over, whatever its body. As a second line of
defence, `external_ref` is unique per channel: a retried create whose first attempt was
stored but not recorded gets `409 external_ref_exists` with the existing todo instead of a
duplicate.

### Endpoints

| Method & path | Body | Response |
|---|---|---|
| `GET /channels/{channel_id}/todos?include_done=true\|false` | — | `{"channel_id", "revision", "todos": [Todo], "open_count": n, "done_count": n, "can_write": bool}` — active todos first (stored order, newest first), then closed todos (if requested) by `completed_at` desc. `open_count` counts active todos, `done_count` closed ones |
| `GET /channels/{channel_id}/todos?status=active\|closed&limit=n&offset=n` | — | same shape plus `"total": n`: a page of the active trees or of the closed todos (see Pages) |
| `GET /channels/{channel_id}/todos?external_ref=…` / `?post_id=…` | — | same shape, only the todos with that `external_ref` / created from that post, any status; 400 if both are empty |
| `GET /channels/{channel_id}/todos/{todo_id}/tree` | — | same shape: the todo and all its descendants, any status, depth-first, siblings oldest first |
| `GET /channels/{channel_id}/todos/{todo_id}/history` | — | `{"todo_id", "entries": [HistoryEntry]}`, newest first; readable for 30 days after the todo was deleted |
| `POST /channels/{channel_id}/todos` | `{"message", "description"?, "assignee_id"?, "parent_id"?, "post_id"?, "reply_to_thread"?, "auto_complete"?, "status"?, "blocked_reason"?, "result"?, "external_ref"?, "creator_id"?}` (`creator_id`: bots only, see Creator) | `201` Todo |
| `GET /channels/{channel_id}/todos/{todo_id}/comments?limit=n&offset=n` | — | `{"comments": [Comment + "can_delete"], "total": n}`, newest first |
| `POST /channels/{channel_id}/todos/{todo_id}/comments` | `{"message", "author_id"?}` (`author_id`: bots only) | `201` Comment + `"can_delete"` |
| `DELETE /channels/{channel_id}/todos/{todo_id}/comments/{comment_id}` | — | `204`; 403 if not allowed, 404 if there is no such comment |
| `POST /channels/{channel_id}/batch` | `{"operations": [Operation]}` (see below) | `{"channel_id", "revision", "refs": {ref: id}, "todos": [Todo], "deleted_ids": [id]}` |
| `PATCH /channels/{channel_id}/todos/{todo_id}` | `{"message"?, "description"?, "auto_complete"?, "result"?, "external_ref"?, "expected_revision"?}` (absent = unchanged, `""` clears `result`/`external_ref`) | Todo |
| `POST /channels/{channel_id}/todos/{todo_id}/status` | `{"status", "blocked_reason"?, "expected_revision"?}` | Todo |
| `POST /channels/{channel_id}/todos/{todo_id}/complete` | `{"expected_revision"?}` or none | Todo (= status `done`) |
| `POST /channels/{channel_id}/todos/{todo_id}/reopen` | `{"expected_revision"?}` or none | Todo (status `open` if it was closed; no change if active) |
| `POST /channels/{channel_id}/todos/{todo_id}/parent` | `{"parent_id": "<todo id>" \| "", "expected_revision"?}` | Todo; 400 on cycle, unknown parent or too deep |
| `POST /channels/{channel_id}/todos/{todo_id}/assign` | `{"assignee_id": "<user id>" \| "", "expected_revision"?}` | Todo |
| `DELETE /channels/{channel_id}/todos/{todo_id}?expected_revision=n` | — | `204` |
| `GET /channels/{channel_id}/members?term=<text>` | — | `[{"id","username","first_name","last_name","nickname","is_bot"?}]`, at most 50 active channel members matching `term` (the first 50 by username if empty), bots included except `shared-todo`; `first_name`/`last_name` are empty when the server's `PrivacySettings.ShowFullName` is off |
| `GET /channels/{channel_id}/todos?series_id=…` | — | same shape, the instances of the series, any status |
| `GET /channels/{channel_id}/recurring` | — | `{"channel_id", "series": [SeriesView], "can_write"}`, oldest first |
| `POST /channels/{channel_id}/recurring` | `{"message", "description"?, "assignee_id"?, "auto_complete"?, "schedule", "paused"?, "creator_id"?}` | `201` SeriesView |
| `GET /channels/{channel_id}/recurring/{series_id}` | — | SeriesView |
| `PATCH /channels/{channel_id}/recurring/{series_id}` | `{"message"?, "description"?, "assignee_id"?, "auto_complete"?, "schedule"?, "expected_revision"?}` | SeriesView; a new `schedule` (replaced whole) counts from now, a new template applies to later instances |
| `POST /channels/{channel_id}/recurring/{series_id}/pause` \| `/resume` | `{"expected_revision"?}` or none | SeriesView; resuming continues from now, nothing missed meanwhile is created |
| `POST /channels/{channel_id}/recurring/{series_id}/run` | none | `201` Todo: an instance now, outside the schedule; `409 previous_active` |
| `DELETE /channels/{channel_id}/recurring/{series_id}?expected_revision=n` | — | `204`; the instances stay |
| `POST /recurring/preview` | `{"schedule", "count"? (1–10, default 5)}` | `{"schedule" (normalized), "rrule", "summary", "next": [ms]}` |
| `GET /assigned?reminder=true\|false&limit=n&offset=n` | — | `{"todos": [AssignedTodo], "total": n}` — active todos assigned to the requesting user across all channels, newest first. `reminder=true` triggers the once-a-day bot summary (as upstream; client sends `X-Timezone-Offset` in minutes) |

### Batches

A batch applies up to 200 operations to one channel in **one atomic write**: either all of
them or, on the first error, none (the error names the operation). Each operation is
validated and applied in order against the list as the earlier ones left it.

| `op` | Fields |
|---|---|
| `create` | `ref`?, `parent_id` \| `parent_ref`, `message`, `description`, `assignee_id`, `auto_complete`, `status` (default `open`), `blocked_reason`, `result`, `external_ref`, `post_id`, `reply_to_thread`, `creator_id` (bots only) |
| `update` | target, `expected_revision`?, any of `message`, `description`, `auto_complete`, `result`, `external_ref` |
| `set_status` | target, `expected_revision`?, `status`, `blocked_reason` |
| `assign` | target, `expected_revision`?, `assignee_id` (`""` unassigns) |
| `set_parent` | target, `expected_revision`?, `parent_id` (`""` = top level) \| `parent_ref` |
| `delete` | target, `expected_revision`? |

*target* is `todo_id`, or `todo_ref` — the `ref` of a todo created by an earlier operation
of the batch (`parent_ref` likewise). Refs are unique in a batch, at most 64 characters.
`expected_revision` is the revision before the batch, so it is not allowed with `todo_ref`.
A field that does not belong to the operation is a 400, not ignored. Todos created by one
batch get consecutive `create_at` times, so siblings keep the batch's order. A todo
created and deleted by the same batch is as if it never existed.

The response lists every todo the batch created or changed — automatic changes included —
in their new state, and the ids of deleted todos (and of closed todos pruned meanwhile).

### History

```go
type HistoryEntry struct {
    At      int64                  `json:"at"`
    ActorID string                 `json:"actor_id"`
    Action  string                 `json:"action"`          // "created" | "updated" | "deleted"
    Auto    bool                   `json:"auto,omitempty"`  // a change the actor did not ask for
    Changes map[string]FieldChange `json:"changes,omitempty"` // field -> {"from", "to"}
}
```

Tracked fields: `message`, `description`, `status`, `blocked_reason`, `assignee_id`,
`parent_id`, `auto_complete`, `result`, `external_ref`, and on creation `creator_id` and
`created_via`. Comments are not history entries. History is recorded after the list
is stored and is best-effort: a failure is logged and never undoes the change. Pruned
todos get a `deleted` entry with `auto`.

`AssignedTodo` = Todo plus `"channel_display_name"`, `"channel_name"`,
`"channel_type"` (`O`/`P`/`D`/`G`), `"team_name"` (empty for DM/GM) and `"can_write"`
(whether the user may change todos in that channel, as in the list response). For a DM
`channel_display_name` is the other user's username.

`post_permalink` is built by the server from `post_id` (`<SiteURL>/_redirect/pl/<post_id>`,
which also works for DMs and GMs)
when the todo is created from a post; clients do not send it.

## WebSocket events

Mattermost prefixes plugin events as `custom_com.github.a-voronkov.shared-todo_<event>`.
One event per request, however many todos it changed.

| Event | Broadcast | Data | Client reaction |
|---|---|---|---|
| `todos_changed` | channel members (`WebsocketBroadcast.ChannelId`) | `{"channel_id", "channel_revision": n, "actor_id", "todo_ids", "deleted_ids", "revisions"}` — `todo_ids` (created and changed) and `deleted_ids` (deleted and pruned) are comma-separated, `revisions` is a JSON object `{id: revision}` encoded as a string (plugin events carry only strings and numbers) | refetch that channel's list (or just the changed todos) if it is displayed; a gap in `channel_revision` means events were missed |
| `recurring_changed` | channel members | `{"channel_id", "channel_revision", "series_ids", "deleted_ids"}` (comma-separated) after every change of the channel's series, the scheduler's included | refetch the series if shown, and the list's `series_count` |
| `assigned_changed` | one user (`UserId`) | `{}` | refetch "Assigned to me" if it is loaded. Sent to the assignees, before and after, of every created, changed or deleted todo and of its parents, whose subtask progress changed |

## Notifications (bot `shared-todo`)

One request sends each recipient **at most one message per kind**: a batch that assigns
someone five todos sends one "assigned you 5 todos" DM listing them, and a thread gets one
reply per kind. A message lists as many todos as fit well within Mattermost's post size
limit and says how many more there are; every bot post is cut to the limit as a last guard.

- Assigning a todo to someone other than yourself (on create or reassign) sends the
  assignee a DM: who assigned it, the message, a link to the channel and, if any, the
  permalink. Controlled by the `NotifyAssignee` setting (default on). Bots get them too.
- Unassigning someone (reassign / unassign) sends them a short DM, under the same
  setting. (Re)assigning a closed todo sends no DMs.
- When someone other than its creator completes, cancels or blocks a todo (directly, or
  automatically because they finished its last subtask), the creator gets a DM; the
  blocked one includes the reason. Moving between `open` and `in_progress` sends nothing.
- A todo created by a recurring series sends its assignee "It is time for a recurring todo…"
  (same setting), also when the assignee set the series up: that reminder is its point. A `run`
  by the assignee themselves sends nothing.
- DMs go only to users who can still read the channel (a creator or former assignee may
  have left it).
- If `reply_to_thread` is set, the bot replies in the original post's thread when
  the todo is created, completed, cancelled, reopened or deleted — unless the thread has
  been moved to another channel since.
- Bot posts never mention anyone: an `@` in a quoted todo or the actor's name is
  followed by a zero-width space, so `@channel` or `@user` in a todo does not notify.
- Daily summary of active assigned todos, as upstream, toggled per user with
  `/todo settings summary on|off` (default on).

Bot messages are English or Russian according to the recipient's Mattermost locale.

## Slash command `/todo` (works in the current channel)

```text
/todo                          list active todos of this channel
/todo list [all]               the same; "all" also lists closed ones
/todo add [@user] <message>    add a todo, optionally assigned to a channel member (or bot)
/todo mine                     active todos assigned to me, across channels
/todo settings summary on|off  daily summary of my assigned todos
/todo help
```

Replies are ephemeral. Listings mark todos in progress and blocked ones (with the reason),
and closed ones as completed or cancelled by whom. In `/todo add @name …` the name ends at
any whitespace and trailing `.,:;!?` are ignored; if no user has that name, nothing is
added and the reply says so (write `\@` to start a todo with a literal `@`). Listings show
at most 50 lines of 200 characters each and say how many more there are.

## Plugin settings (System Console)

- `NotifyAssignee` (bool, default true)
- `MaxDoneTodosPerChannel` (number, default 500; empty or not a positive number means 500)

## Webapp

- Right-hand sidebar "Todos", opened from the channel header button, the app bar
  icon, and the post menu action "Add todo" (prefills the message from the post). The
  subtitle names the channel as people see it: the other person's `@username` in a DM,
  never the DM channel's internal name.
- Three tabs, each with a gray count badge (hidden at 0): **Channel** (the current
  channel's active todos as trees; follows channel switches; badge `open_count`),
  **Assigned to me** (across channels, grouped by channel, click opens the channel; badge:
  its `total`) and **Completed** (the current channel's done and cancelled todos, most
  recently closed first, flat with "↳ parent"; badge `done_count`).
- Every list shows 20 units and "Show more" adds 20 (see Pages); a refresh keeps the
  number shown.
- Each todo: a status chip at the start of its title that opens a menu of the five statuses
  (choosing "Blocked" asks for the reason), markdown message and description (host
  `window.PostUtils`), the blocked reason and the result, permalink, assignee chip
  (avatar + name, a BOT tag for bots, click to reassign), a "💬 N" comment count next to it
  (hidden at 0), "created by … [via bot] · date" (closed todos also say who closed them and
  when), menu: Edit, Add comment, Assign…, Unassign, Add subtask, Make subtask of…, Move to
  top level (if it has a parent), Delete (only if `can_delete`).
- Clicking a todo (not a link or control in it), its comment count or "Add comment" opens its
  comments below it: the latest 20, oldest at the top, "Show earlier comments", each with
  its author, date, markdown text and Delete when allowed, and a box to write a new one
  (Enter sends, Shift+Enter is a new line).
- Edit sends `expected_revision`; if the todo changed meanwhile, the form closes with
  "This todo was changed meanwhile; showing the current version" and the list refreshes.
- Subtasks: rendered as an indented tree under their parent (subtasks oldest first),
  with a collapse/expand toggle and a "done/total" progress badge
  (`subtask_done_count`/`subtask_count`) on parents. "Add subtask" opens the add
  form with `parent_id` preset; "Add existing as subtask…" and "Make subtask of…"
  open a todo picker (searchable list of the channel's todos, excluding the todo
  itself and its own descendants) and call `/parent`.
- Edit mode of a todo that has subtasks (`subtask_count > 0`) shows the checkbox
  "Close when all subtasks are done" (`auto_complete`); it is not shown otherwise.
  Auto-completed todos show "Closed automatically" next to who/when.
- Add form: message, description, assignee picker (channel members via
  `/channels/{id}/members`), "Reply in thread" checkbox when created from a post.
- Recurring todos: the header's "+ Add todo" is a split button whose `▾` offers "Add recurring
  todo…". The recurring form (also for editing) has the template fields and the schedule:
  "Repeat every N day/week/month", weekday toggles, day of month or Nth weekday, time chips, time
  zone, start and optional end date, and a live summary with the next occurrences from
  `/recurring/preview`. Below the Channel tab, "Show recurring (n)" lists the series with their
  summary, next occurrence or Paused/Finished, a warning when the last occurrence was skipped,
  and Edit, Create now, Pause/Resume, Delete. Instances show a `↻` mark.
- UI strings in English and Russian by the current user's locale.
- No bundled React-dependent UI libraries (no react-bootstrap, react-select,
  mattermost-redux): only host externals (`react`, `react-dom`, `redux`,
  `react-redux`), so the same code runs on React 18 and React 19.
