# Shared Todo — design

Based on [mattermost-plugin-todo](https://github.com/mattermost-community/mattermost-plugin-todo),
but todos are **shared per channel** instead of personal:

- Every channel, private channel, DM and group DM has its own todo list. Every
  member of the channel sees the same list and the same statuses.
- A todo can be assigned to one member of the channel, or to nobody.
- Completed todos are kept and can be shown ("Show completed") and reopened.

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
    CreatorID     string `json:"creator_id"`
    AssigneeID    string `json:"assignee_id,omitempty"` // "" = unassigned
    Status        string `json:"status"`                // "open" | "done"
    AutoComplete  bool   `json:"auto_complete,omitempty"`  // complete when all subtasks are done
    AutoCompleted bool   `json:"auto_completed,omitempty"` // was completed by AutoComplete, not by a person
    CreateAt      int64  `json:"create_at"`             // ms
    UpdateAt      int64  `json:"update_at"`
    CompletedAt   int64  `json:"completed_at,omitempty"`
    CompletedBy   string `json:"completed_by,omitempty"`
}
```

### Subtasks

Todos of a channel form trees through `parent_id`:

- A parent is always a todo of the same channel; no cycles; at most 10 levels
  (a root todo is level 1).
- `auto_complete` ("Close when all subtasks are done") is a per-todo flag. When it is
  set and the todo has at least one subtask:
  - the todo completes automatically as soon as all its direct subtasks are done
    (`completed_by` = the user whose action finished the last subtask,
    `auto_completed` = true); this cascades up the tree;
  - an auto-completed todo reopens automatically when one of its subtasks is reopened,
    an open subtask is added or moved under it; this also cascades up;
  - a todo completed by a person is never reopened automatically;
  - turning the flag on applies it at once (all subtasks done → completes now);
    turning it off keeps the current status and clears `auto_completed`.
- Deleting a todo moves its subtasks up to its parent (they are not deleted).
- Moving a todo (`/parent`) re-evaluates both the old and the new parent.
- Completed todos that are still part of a tree in use (they have subtasks, or
  their parent is open) are never pruned by `MaxDoneTodosPerChannel`.
- Responses carry `subtask_count` and `subtask_done_count` (direct subtasks) for
  every todo, so clients can show progress and decide whether to offer the
  `auto_complete` checkbox even when completed subtasks are not loaded.

Storage is the plugin KV store:

- `ch_<channelID>` — JSON `{"todos": [Todo…]}`, every todo of the channel. Open
  todos newest first; done todos are kept up to the `MaxDoneTodosPerChannel`
  setting (oldest completed are pruned). Updated with `KVCompareAndSet` and retries.
- `asg_<userID>` — JSON `[{"channel_id","todo_id"}…]`, an index of the open todos
  assigned to the user, for the "Assigned to me" view and the daily summary. It is
  best-effort: readers resolve each ref against `ch_<channelID>` and drop stale ones.
- `reminder_<userID>`, `reminder_enabled_<userID>` — daily summary bookkeeping (as upstream).

## Permissions

All checks are server-side, per request, for the user in `Mattermost-User-ID`.

- **Read** a channel's list: `HasPermissionToChannel(user, channel, read_channel)`.
- **Write** (create, edit, assign, complete, reopen): read permission **and**
  `create_post` in the channel, and the channel is not archived.
- **Delete**: write permission **and** one of: the user is the todo's creator; the
  channel is a DM/GM; the user is a channel admin or system admin
  (`manage_channel_roles` in the channel or `manage_system`).
- **Assignee** must be a current member of the channel, not a bot, not deactivated.

## REST API

Base: `/plugins/com.github.a-voronkov.shared-todo/api/v1`. All requests are
authenticated by Mattermost (`Mattermost-User-ID` header); the webapp must send
`X-Requested-With: XMLHttpRequest` and the CSRF header (`X-CSRF-Token` from the
`MMCSRF` cookie) on non-GET requests. Errors: non-2xx with body `{"error": "<message>"}`.
Statuses: 400 bad input, 401 no `Mattermost-User-ID`, 403 no permission, 404 unknown
channel/todo (also for a channel the user cannot read, so its existence is not
revealed), 409 a limit was reached (too many open todos, the channel's stored list
would exceed 4 MiB) or concurrent writers kept winning the race (retry), 500 otherwise.

Every todo in a response carries extra computed fields for the requesting user:
`"can_delete": bool`, `"subtask_count": n`, `"subtask_done_count": n`.

The list is flat; clients build the tree from `parent_id`. A todo whose parent is
not in the response (e.g. an open subtask of a completed parent while completed
todos are hidden) is shown at the top level.

Requests that ask for the state a todo already has (complete a done todo, reopen an
open one, assign the current assignee, set the current parent, a `PATCH` without any
field) succeed and change nothing: no events, no notifications.

`assign` and `parent` require their field to be present: a missing or misspelled
field is a 400, never read as "unassign" or "make it a root todo".

| Method & path | Body | Response |
|---|---|---|
| `GET /channels/{channel_id}/todos?include_done=true\|false` | — | `{"channel_id", "todos": [Todo], "open_count": n, "done_count": n, "can_write": bool}` — open todos first (stored order, newest first), then done todos (if requested) by `completed_at` desc |
| `POST /channels/{channel_id}/todos` | `{"message", "description"?, "assignee_id"?, "parent_id"?, "post_id"?, "reply_to_thread"?}` | `201` Todo |
| `PATCH /channels/{channel_id}/todos/{todo_id}` | `{"message"?, "description"?, "auto_complete"?}` (absent = unchanged) | Todo |
| `POST /channels/{channel_id}/todos/{todo_id}/parent` | `{"parent_id": "<todo id>" \| ""}` — make it a subtask of another todo of the channel, or a root todo | Todo; 400 on cycle, unknown parent or too deep |
| `POST /channels/{channel_id}/todos/{todo_id}/assign` | `{"assignee_id": "<user id>" \| ""}` | Todo |
| `POST /channels/{channel_id}/todos/{todo_id}/complete` | — | Todo |
| `POST /channels/{channel_id}/todos/{todo_id}/reopen` | — | Todo |
| `DELETE /channels/{channel_id}/todos/{todo_id}` | — | `204` |
| `GET /channels/{channel_id}/members?term=<text>` | — | `[{"id","username","first_name","last_name","nickname"}]`, at most 50 active non-bot channel members matching `term` (the first 50 by username if empty); `first_name`/`last_name` are empty when the server's `PrivacySettings.ShowFullName` is off |
| `GET /assigned?reminder=true\|false` | — | `{"todos": [AssignedTodo]}` — open todos assigned to the requesting user across all channels, newest first. `reminder=true` triggers the once-a-day bot summary (as upstream; client sends `X-Timezone-Offset` in minutes) |

`AssignedTodo` = Todo plus `"channel_display_name"`, `"channel_name"`,
`"channel_type"` (`O`/`P`/`D`/`G`), `"team_name"` (empty for DM/GM) and `"can_write"`
(whether the user may change todos in that channel, as in the list response). For a DM
`channel_display_name` is the other user's username.

`post_permalink` is built by the server from `post_id` (`<SiteURL>/_redirect/pl/<post_id>`,
which also works for DMs and GMs)
when the todo is created from a post; clients do not send it.

## WebSocket events

Mattermost prefixes plugin events as `custom_com.github.a-voronkov.shared-todo_<event>`.

| Event | Broadcast | Data | Client reaction |
|---|---|---|---|
| `todos_changed` | channel members (`WebsocketBroadcast.ChannelId`) | `{"channel_id"}` | refetch that channel's list if it is displayed |
| `assigned_changed` | one user (`UserId`) | `{}` | refetch "Assigned to me" if it is loaded. Sent to the assignees of a changed todo, of todos whose status flipped with it, and of its parents (before and after a move), whose subtask progress changed |

## Notifications (bot `shared-todo`)

- Assigning a todo to someone other than yourself (on create or reassign) sends the
  assignee a DM: who assigned it, the message, a link to the channel and, if any, the
  permalink. Controlled by the `NotifyAssignee` setting (default on).
- Unassigning someone (reassign / unassign) sends them a short DM, under the same
  setting. (Re)assigning a completed todo sends no DMs.
- When someone other than its creator completes a todo (directly, or automatically because
  they finished its last subtask), the creator gets a DM.
- DMs go only to users who can still read the channel (a creator or former assignee may
  have left it).
- If `reply_to_thread` is set, the bot replies in the original post's thread when
  the todo is created, completed, reopened or deleted — unless the thread has been
  moved to another channel since.
- Bot posts never mention anyone: an `@` in a quoted todo or the actor's name is
  followed by a zero-width space, so `@channel` or `@user` in a todo does not notify.
- Daily summary of open assigned todos, as upstream, toggled per user with
  `/todo settings summary on|off` (default on).

Bot messages are English or Russian according to the recipient's Mattermost locale.

## Slash command `/todo` (works in the current channel)

```text
/todo                          list open todos of this channel
/todo list [all]               the same; "all" also lists completed ones
/todo add [@user] <message>    add a todo, optionally assigned to a channel member
/todo mine                     open todos assigned to me, across channels
/todo settings summary on|off  daily summary of my assigned todos
/todo help
```

Replies are ephemeral. In `/todo add @name …` the name ends at any whitespace and
trailing `.,:;!?` are ignored; if no user has that name, nothing is added and the
reply says so (write `\@` to start a todo with a literal `@`). Listings show at most
50 lines of 200 characters each and say how many more there are.

## Plugin settings (System Console)

- `NotifyAssignee` (bool, default true)
- `MaxDoneTodosPerChannel` (number, default 500; empty or not a positive number means 500)

## Webapp

- Right-hand sidebar "Todos", opened from the channel header button, the app bar
  icon, and the post menu action "Add todo" (prefills the message from the post).
- Two tabs: **Channel** (the current channel's list; follows channel switches) and
  **Assigned to me** (across channels, grouped by channel, click opens the channel).
- Channel tab: open todos; a "Show completed (N)" toggle (remembered in
  `localStorage`) shows done todos struck through with who/when completed, and a
  checkbox to reopen them.
- Each todo: checkbox (complete/reopen), markdown message and description (host
  `window.PostUtils`), permalink, assignee chip (avatar + name, click to reassign),
  "created by … · date", menu: Edit, Assign…, Unassign, Add subtask, Make subtask of…,
  Move to top level (if it has a parent), Delete (only if `can_delete`).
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
- UI strings in English and Russian by the current user's locale.
- No bundled React-dependent UI libraries (no react-bootstrap, react-select,
  mattermost-redux): only host externals (`react`, `react-dom`, `redux`,
  `react-redux`), so the same code runs on React 18 and React 19.
