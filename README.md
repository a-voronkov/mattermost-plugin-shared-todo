# Shared Todo for Mattermost

Shared todo lists for every channel, private channel, direct message and group
message. Based on
[mattermost-plugin-todo](https://github.com/mattermost-community/mattermost-plugin-todo),
but the list belongs to the channel, not to a person:

- Everybody in a channel sees the same list and the same statuses.
- A todo can be assigned to one member of the channel, or to nobody.
- Completed todos are kept: turn on **Show completed** to see and reopen them.
- Todos can have subtasks, nested up to 10 levels. A todo with subtasks can be set to
  **close when all subtasks are done**.
- **Assigned to me** collects your open todos from all channels. Once a day the bot
  can send you a summary of them.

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
- **Add todo** from a post's "…" menu fills the todo from the post. Tick
  **Reply in thread** and the bot posts in that thread when the todo changes.
- Slash command in any channel:

  ```text
  /todo                          open todos of this channel
  /todo list all                 open and completed todos
  /todo add [@user] <message>    add a todo, optionally assigned
  /todo mine                     your open todos in all channels
  /todo settings summary on|off  daily summary of your todos
  ```

Who can do what: any member who can post in the channel can add, edit, assign,
complete and reopen todos. A todo can be deleted by its creator, by channel and
system admins, and by any member of a direct or group message.

## Settings

- **Notify assignees**: the bot messages people when a todo is assigned to them or
  taken off them. On by default.
- **Completed todos kept per channel**: older completed todos beyond this number
  are deleted. 500 by default.

## Development

The design and the REST/WebSocket contract are in [docs/DESIGN.md](docs/DESIGN.md).

- `server/`: Go, `go test ./...`
- `webapp/`: TypeScript and React. `MM_TARGET=mm12` (default) or `MM_TARGET=mm11`
  selects the bundle: `cd webapp && npm ci && MM_TARGET=mm11 npm run build`
- `build/bundle.sh <mm12|mm11> [version]` packs a bundle from built parts.

CI on GitHub Actions runs the Go tests, runs the webapp tests against both React 18
and React 19, and builds both bundles. Pushing a `v*` tag publishes a release with
both bundles attached.

## License

MIT, see [LICENSE](LICENSE). Parts derived from mattermost-plugin-todo are under
the Apache License 2.0, see [NOTICE](NOTICE).
