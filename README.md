# Shared Todo for Mattermost

Shared todo lists for every channel, private channel, direct message and group
message, with assignees, a history of completed todos and subtask trees. One source,
two release bundles: one for Mattermost 12+ (React 19) and one for Mattermost 11
(React 18, tested on 11.3).

## Where it comes from

The idea, the slash command and the overall shape come from
[mattermost-community/mattermost-plugin-todo](https://github.com/mattermost-community/mattermost-plugin-todo),
the community Todo plugin. That plugin keeps **personal** lists: your own todos, plus
todos you send to someone else, which they accept or decline.

This plugin turns that around: **the list belongs to the conversation**. Server and web
app are rewritten for that model; the parts that follow the original are credited in
[NOTICE](NOTICE).

| | mattermost-plugin-todo | Shared Todo |
| --- | --- | --- |
| Whose list | Each user's own | Each channel's, DM's and GM's, the same for everyone in it |
| Giving work to someone | Send a todo; they accept or decline | Assign to one channel member — a person or a bot — or to nobody; reassign any time |
| Statuses | Open or done | Planned, in progress, blocked (with a reason), done, cancelled |
| Completed todos | Disappear | Kept and shown on request, can be reopened |
| Structure | Flat | Subtask trees, up to 10 levels, optional automatic completion |
| Automation | — | REST API for agents: atomic batches, idempotent retries, revisions, history |
| Recurring todos | — | Daily, weekly or monthly schedules, several times a day, in any time zone |
| Mattermost versions | One build | A bundle for 12+ (React 19) and one for 11.x (React 18) |

## What it does

- **One list per conversation.** Everybody who can read a channel sees the same list and
  the same statuses; the sidebar follows you as you switch channels.
- **Assignees.** A todo can be assigned to one active member of the channel — a person or a
  bot — or to nobody. The bot tells people when a todo is assigned to them or taken off them.
- **Statuses.** Each todo is planned, in progress, blocked (with a reason), done or
  cancelled; pick it from the status chip.
- **Closed todos are kept.** Turn on **Show closed** to see who completed or cancelled what
  and when, and to reopen a todo. Old ones are pruned past a configurable number.
- **Subtasks.** Add a subtask, make an existing todo a subtask of another, or move it back
  to the top level. A parent shows its progress (done/total; cancelled subtasks do not
  count). While editing a todo that has subtasks you can tick **Close when all subtasks
  are done**: the parent then completes by itself when its last subtask is done, and
  reopens if one of them is reopened.
- **Recurring todos.** "Add recurring todo…" (the arrow next to **Add todo**) sets up a todo
  that appears in the list by itself: every N days, on chosen weekdays, on a day of the month
  or its Nth weekday, at one or more times of day, in your time zone. While the previous one is
  still open, the next is skipped. **Show recurring** below the list shows them, to edit, pause,
  run now or delete.
- **Assigned to me** collects your active todos from all channels; once a day the bot can
  send you a summary of them.
- **Todos from posts.** "Add todo" in a post's menu fills the todo from the post; the bot can
  reply in that thread when the todo is created, completed, cancelled, reopened or deleted.
- **For agents.** A bot with its own token can be given work and report on it through the
  REST API: create a whole tree in one atomic batch, retry safely with `Idempotency-Key`,
  find its tree again by `external_ref`, never overwrite a person's change
  (`expected_revision`), and read each todo's history. See the
  [API reference](docs/DESIGN.md#rest-api).
- **`/todo` command** in any channel, and the interface in English and Russian.

## Which bundle to install

Each [release](https://github.com/a-voronkov/mattermost-plugin-shared-todo/releases)
has two bundles of the same plugin. Install the one that matches your server:

| Bundle | Mattermost | Why |
| --- | --- | --- |
| `com.github.a-voronkov.shared-todo-<version>-mm12.tar.gz` | 12.0 and later | Built for React 19 and the JSX runtime Mattermost 12 provides to plugins |
| `com.github.a-voronkov.shared-todo-<version>-mm11.tar.gz` | 11.x (for example 11.3) | Built for React 18; Mattermost 11 does not provide a JSX runtime to plugins |

Upload it in **System Console → Plugins → Plugin Management**, or with
`mmctl plugin add <bundle>` and `mmctl plugin enable com.github.a-voronkov.shared-todo`.

The plugin's `/todo` command conflicts with the original Todo plugin, so disable
that plugin first. Todos of the original plugin are personal and are not migrated.

## Using it

- Open the list with the **Todos** button in the channel header or the app bar.
- Each todo's **⋮** menu has edit, assign, subtask and delete actions; click the assignee
  chip to reassign.
- Slash command in any channel:

  ```text
  /todo                          active todos of this channel
  /todo list all                 active and closed todos
  /todo add [@user] <message>    add a todo, optionally assigned
  /todo mine                     your open todos in all channels
  /todo settings summary on|off  daily summary of your todos
  ```

Who can do what: any member who can post in the channel — bots included — can add,
edit, assign and change the status of todos. A todo can be deleted by its creator, by channel and
system admins, and by any member of a direct or group message.

## Settings

- **Notify assignees**: the bot messages people when a todo is assigned to them or
  taken off them. On by default.
- **Completed todos kept per channel**: older closed (done or cancelled) todos beyond
  this number are deleted. 500 by default.

## Development

The design and the REST/WebSocket contract are in [docs/DESIGN.md](docs/DESIGN.md).

| Directory | What | Checks |
| --- | --- | --- |
| `server/` | Go plugin: storage in the plugin KV store, permissions, REST API, bot, `/todo` | `go vet ./...`, `go test -race ./...`, golangci-lint |
| `webapp/` | TypeScript and React sidebar | `npm run lint`, `npm run check-types`, `npm test` |
| `build/bundle.sh` | Packs one release bundle: `build/bundle.sh <mm12\|mm11> [version]` | |
| `e2e/` | End-to-end check of a bundle on a real Mattermost in Docker: `e2e/run.sh <bundle> <image tag>` | |

`MM_TARGET=mm12` (default) or `MM_TARGET=mm11` selects which bundle the webapp build
produces: `cd webapp && npm ci && MM_TARGET=mm11 npm run build`.

### Pipeline

Everything runs on GitHub Actions ([ci.yml](.github/workflows/ci.yml)) for every pull
request and every push to `main`:

1. **Server**: gofmt, `go mod verify`, `go vet`, unit tests with the race detector and
   coverage, golangci-lint.
2. **Webapp**, once against React 19 and once against React 18: ESLint, TypeScript,
   unit tests with coverage.
3. **Bundles** ([build.yml](.github/workflows/build.yml)): server binaries for Linux,
   macOS and Windows (amd64/arm64), the webapp for both targets, and checks that the mm11
   bundle does not need a JSX runtime from the server, that neither bundle carries its own
   copy of React, and that each archive contains exactly what a plugin needs with the right
   minimum server version.
4. **End to end** on real servers in Docker: the mm11 bundle on Mattermost 11.3.0, the mm12
   bundle on 12.0 and 12.1. Each run installs and enables the bundle, drives the plugin's API
   (todos, assignment, subtasks with automatic completion and reopening, the slash command,
   permissions) and opens the web app in Chromium to check that the sidebar renders.
   Server logs, the browser console and a screenshot are kept as artifacts.

Pushing a tag `v<version>` that matches `plugin.json` runs the same pipeline and, if it
passes, publishes a release with both bundles ([release.yml](.github/workflows/release.yml)).

## License

MIT, see [LICENSE](LICENSE). Parts derived from mattermost-plugin-todo are under
the Apache License 2.0, see [NOTICE](NOTICE).
