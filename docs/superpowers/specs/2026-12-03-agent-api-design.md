# Shared Todo for agents (v0.2.0) — design

Status: approved by the owner on 2026-12-03. Source: requirements from Bob, an OpenClaw agent that
wants to track the work it is given in a channel as a todo tree, plus a UI fix.

## Goals

An agent (a bot account calling the REST API with its own token) can:

1. be the assignee of a todo;
2. create a whole tree in one atomic request, `auto_complete` included;
3. retry any write without creating duplicates, and find its tree again after a restart;
4. report progress with richer statuses (`in_progress`, `blocked` with a reason, `cancelled`);
5. never overwrite a change a person made meanwhile (optimistic concurrency), and read who
   changed what;
6. sync efficiently: one tree at a time, events that say what changed.

People see the new statuses in the sidebar and can assign todos to bots. Out of scope: history in
the UI (API only, owner's decision), per-bot allowlists (owner's decision: every bot member of the
channel may be an assignee).

## 1. Data model

`Todo` gains:

| field            | type   | notes |
|------------------|--------|-------|
| `status`         | string | `open`, `in_progress`, `blocked`, `done`, `cancelled` |
| `blocked_reason` | string | required (non-blank, ≤ 1000 chars) when `blocked`; cleared on any other status |
| `revision`       | int64  | 1 at creation, +1 on every change of the stored todo, automatic ones included |
| `updated_by`     | string | user id of the last change's actor |
| `result`         | string | free text / link to the outcome, ≤ 4000 chars |
| `external_ref`   | string | caller's stable id, unique among the channel's todos, ≤ 256 chars, trimmed |

*Active* statuses are `open`, `in_progress`, `blocked`; *closed* are `done`, `cancelled`.
`Todo.IsOpen()` keeps its name and means *active*. Everything that today means "not done" means
"active": the assignment index and "assigned to me", the 1000-open-todos limit, `open_count`,
reminders, `/todo mine`. Closed todos are what "show completed" / `include_done` / `/todo list all`
add, what `done_count` counts, and what `PruneDone` prunes. `completed_at`/`completed_by` are set
when a todo becomes closed (either status) and cleared when it becomes active.

Progress and auto-complete ignore cancelled subtasks:
- `subtask_count` = direct subtasks that are not cancelled; `subtask_done_count` = direct subtasks done.
- `Reconcile`: for a parent with `auto_complete`, let *counted* be its non-cancelled children.
  If counted is non-empty and all are done and the parent is active → parent becomes `done`
  (auto-completed). If a counted child is active and the parent is `done` and auto-completed →
  parent becomes `open`. A cancelled parent is never changed automatically. All children
  cancelled → nothing happens.
- An active parent in `in_progress`/`blocked` auto-completes like an `open` one.

Stored list: `{"rev": N, "todos": [...]}`; `rev` (the *channel revision*) grows by one on every
stored write. Old data (no `rev`, no `revision`, statuses `open`/`done`) needs no migration:
revision 0 is a valid starting point.

Revision bookkeeping is generic: after an update function ran, every todo whose content differs
from its pre-update copy (ignoring `revision`, `update_at`, `updated_by`) gets
`revision = before+1`, `update_at = now`, `updated_by = actor`; a created todo gets revision 1.
No operation sets `update_at` by hand any more.

## 2. One mutation core

All writes go through `Service.apply(actor, channel, ops)`:

1. **Validate outside the store loop** (calls to Mattermost): texts, assignees (cached per id),
   posts, op shapes. Errors carry the op index.
2. **Inside the compare-and-set loop**: resolve refs, apply ops in order to the list with the
   rules below, run `Reconcile` for every touched chain, prune closed todos (never one the
   batch touched), bump revisions, bump the channel revision. Any error → nothing stored.
3. **Side effects from the diff** between the list before and after (see §5).

Operations (`op` field):

| op           | fields |
|--------------|--------|
| `create`     | `ref`?, `parent_id` \| `parent_ref`, `message`, `description`, `assignee_id`, `auto_complete`, `status` (default `open`), `blocked_reason`, `result`, `external_ref`, `post_id`, `reply_to_thread` |
| `update`     | target, `expected_revision`?, any of `message`, `description`, `auto_complete`, `result`, `external_ref` (pointers: absent = unchanged; `""` clears result/external_ref) |
| `set_status` | target, `expected_revision`?, `status`, `blocked_reason` |
| `assign`     | target, `expected_revision`?, `assignee_id` (required, `""` unassigns) |
| `set_parent` | target, `expected_revision`?, `parent_id` \| `parent_ref` (required, `""` = top level) |
| `delete`     | target, `expected_revision`? |

*target* is `todo_id` (an existing todo) or `todo_ref` (a todo created earlier in the batch).
`ref` values are unique within a batch, 1–64 chars. `parent_ref` must name an earlier `create`.

Rules: as today (tree depth ≤ 10, no cycles, same channel, assignee must be a channel member,
delete only by creator or moderator), plus:
- `expected_revision` mismatch → `409`, `code: "revision_mismatch"`, `todo`: current view.
  Checked against the stored todo inside the loop, so it is atomic.
- `external_ref` already used by another todo of the channel → `409`,
  `code: "external_ref_exists"`, `todo`: that todo's view.
- `blocked` without a reason → `400`. A `blocked_reason` with another status → `400`.
- Ops that change nothing are no-ops (e.g. `set_status` to the current status). A batch where
  every op is a no-op stores nothing, bumps nothing and sends nothing.
- Limits: 200 ops per batch; open-todo and list-size limits checked on the result.

### HTTP

New:
- `POST /channels/{channel_id}/batch` — body `{"operations": [...]}`. `200` with
  `{"channel_id", "revision", "refs": {ref: id}, "todos": [views of every todo created or
  changed by the batch, automatic changes included], "deleted_ids": [...]}`.
  Error: `{"error", "code"?, "operation"?: index, "todo"?: view}`.
- `POST /channels/{channel_id}/todos/{todo_id}/status` — `{status, blocked_reason?, expected_revision?}`.
- `GET  /channels/{channel_id}/todos/{todo_id}/tree` — `{channel_id, revision, todos}`: the todo
  and all its descendants, every status, depth-first, siblings oldest first.
- `GET  /channels/{channel_id}/todos/{todo_id}/history` — `{todo_id, entries}`, newest first (§4).
- `GET  /channels/{channel_id}/todos?external_ref=…` / `?post_id=…` — only matching todos, every
  status, same response shape as the list.

Changed (backward compatible):
- every single-todo write is a one-op batch internally and accepts `expected_revision`
  (body; `?expected_revision=` for DELETE); responses unchanged (the todo view);
- `POST …/todos` also accepts `auto_complete`, `status`, `blocked_reason`, `result`, `external_ref`;
- `PATCH …/todos/{id}` also accepts `result`, `external_ref`;
- `complete` = `set_status done`; `reopen` = `set_status open` when closed, no-op when active;
- list response gains `revision`; todo views gain the new fields;
- members gain `is_bot`.

## 3. Idempotency

Every `POST`, `PATCH` and `DELETE` honours an `Idempotency-Key` header (1–255 chars).

- Record key: `idem_` + hex(sha256(user id, method, path, header))[:40]. Value:
  `{state: "pending"|"done", fingerprint: sha256(body), expires_at, status, body}`. KV expiry 24 h.
- Claim with an atomic insert. If the key exists:
  `done` + same fingerprint → replay status and body with header `Idempotent-Replayed: true`;
  different fingerprint → `422`, `code: "idempotency_key_reused"`;
  `pending` younger than 60 s → `409`, `code: "in_progress"`; older (a crashed request) → take it
  over with compare-and-set.
- After the handler: store 2xx and 4xx responses except `409`; on `409`/5xx delete the claim so
  a retry runs again.
- `external_ref` is the second line of defence: if the server dies between writing the list and
  recording the response, a retried create with the same `external_ref` gets
  `external_ref_exists` and the existing todo instead of a duplicate.

## 4. History

Per todo, key `hist_<todoID>`: `{"channel_id", "entries": [...]}`, at most 200 entries (oldest
dropped), appended with compare-and-set after the list is stored (secondary data, like the
assignment index: failures are logged, never undo the change).

Entry: `{"at", "actor_id", "action": "created"|"updated"|"deleted", "auto": bool, "changes":
{field: {"from", "to"}}}` over `message`, `description`, `status`, `blocked_reason`,
`assignee_id`, `parent_id`, `auto_complete`, `result`, `external_ref`. `auto` marks changes the
actor did not ask for (a parent auto-completed, subtasks moved up after a delete). A deleted or
pruned todo's history expires 30 days later. History endpoint: channel must be readable and the
record's `channel_id` must match; works for deleted todos while the record lives.

## 5. Side effects from the diff

Let *created*, *deleted* (explicit deletes only; pruned todos are silent) and *changed* come from
the before/after lists.

- Assignment index: one `SyncAssignments` per (user, channel) with every affected todo id.
- DMs (only to readers of the channel, never to the actor, unchanged rules):
  - assigned: a created active todo with an assignee, or an assignee change on an active todo
    (old assignee gets "unassigned", new gets "assigned"), if `NotifyAssignee`;
  - creator: a todo became `done` ("completed"), `cancelled` ("cancelled"), `blocked`
    ("blocked", with the reason).
  - **One DM per recipient and kind per request**: one todo → today's text; several → a
    `….many` text listing them.
- Thread replies (todos with `reply_to_thread`): created, completed, cancelled, reopened
  (closed → active), deleted. Grouped per root post and kind: one reply per group, `….many`
  text for several. Moves between active statuses post nothing.
- `assigned_changed` to the assignees (before and after) of every created/changed/deleted todo
  and of the ancestors (before and after) of each of them.
- `todos_changed` once per request, broadcast to the channel, payload (strings and numbers only,
  because plugin RPC gob-encodes it): `channel_id`, `channel_revision` (int64), `actor_id`,
  `todo_ids` (comma-separated, created + changed), `deleted_ids` (comma-separated, deleted +
  pruned), `revisions` (JSON object id → revision, as a string).

## 6. Bots as assignees

`checkAssignee` accepts bots that are members of the channel, except the plugin's own bot.
The members endpoint returns them with `is_bot: true`; the picker shows a BOT tag. `/todo add
@bot …` works. DMs to bot assignees are sent like any other.

## 7. Slash command

`/todo list` shows `in_progress`/`blocked` markers (with the reason); `/todo list all` lists
cancelled todos with a marker among the closed ones. Help text mentions statuses.

## 8. Web app

- Types/client for every new field and endpoint used by the UI (`setStatus`, `result`,
  `expected_revision`, error `code`/`todo`).
- **Status dropdown** replaces the checkbox: a chip with the current status opening a menu of
  the five statuses; choosing `blocked` asks for the reason inline. Keyboard accessible.
  Closed todos are styled as done today; cancelled ones additionally muted.
- Blocked reason and result shown under the message (result rendered as markdown); result
  editable in the edit form; edit sends `expected_revision`, and on `revision_mismatch` shows
  "This todo was changed meanwhile; showing the current version" and refreshes.
- Every `status === 'open'`/`'done'` check moves to `isActive()`/`isClosed()` helpers.
- Assignee picker: bots with a BOT tag.
- **Header fix**: the subtitle under the RHS title never shows a raw channel name. DM → the
  other user's `@username` (profile loaded if missing); GM → its display name; other channels
  → display name; nothing if none is known.
- en/ru texts for statuses, prompts and errors.

## 9. Testing

- Go: unit tests per rule above (statuses, reconcile with cancelled, revisions, batch refs and
  atomicity, expected_revision, external_ref, idempotency incl. replay/reuse/in-progress/takeover,
  history caps and expiry, aggregated notifications, events payload, bots, tree/lookup).
- Web: Jest for the status dropdown, conflict handling, header subtitle, bot tag.
- e2e (MM 11.3, 12.0, 12.1): a bot created through the REST API is added to the channel; the
  bot's token creates a tree with one batch under an `Idempotency-Key`, the retry returns the
  same ids, a duplicate `external_ref` gets 409, a stale `expected_revision` gets 409,
  `in_progress`/`blocked`/`cancelled` round-trip, tree and history endpoints answer; the UI
  shows the status chip.
- Docs: `docs/DESIGN.md` API section, README feature list.

## Delivery

One branch `feat/agent-api`, one PR: server by Claude, web app by Codex from this spec in
parallel, local multi-agent + Codex review before the PR, then CI and the GitHub Codex gate;
release v0.2.0.
