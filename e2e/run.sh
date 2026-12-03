#!/usr/bin/env bash
# End-to-end check of one plugin bundle on a real Mattermost server.
#
#   e2e/run.sh <bundle.tar.gz> <mattermost image tag> [artifacts dir]
#
# Starts PostgreSQL and Mattermost Team Edition in Docker, installs and enables the bundle,
# then drives the plugin through Mattermost's own REST API (todos, subtasks with automatic
# completion, assignment, the slash command) and finally opens the web app in Chromium to
# check that the bundle loads and renders on that server's React. Meant for CI runners:
# it needs Docker, curl, node and the playwright package (see e2e/package.json).
set -euo pipefail

bundle="${1:?usage: e2e/run.sh <bundle.tar.gz> <image tag> [artifacts dir]}"
tag="${2:?usage: e2e/run.sh <bundle.tar.gz> <image tag> [artifacts dir]}"
artifacts="${3:-e2e-artifacts}"
mkdir -p "$artifacts"

here="$(cd "$(dirname "$0")" && pwd)"
plugin_id="$(node -p "require('$here/../plugin.json').id")"
url="http://localhost:8065"
net="todo-e2e"
password="E2e-password-1234"

cleanup() {
  docker logs todo-e2e-mm > "$artifacts/mattermost.log" 2>&1 || true
  docker rm -f todo-e2e-mm todo-e2e-db > /dev/null 2>&1 || true
  docker network rm "$net" > /dev/null 2>&1 || true
}
trap cleanup EXIT

fail() { echo "E2E FAILED: $*" >&2; exit 1; }
step() { echo "--- $*"; }

# --- server ---

step "starting Mattermost $tag"
docker network create "$net" > /dev/null
docker run -d --name todo-e2e-db --network "$net" \
  -e POSTGRES_USER=mmuser -e POSTGRES_PASSWORD=mmpass -e POSTGRES_DB=mattermost \
  postgres:16-alpine > /dev/null
docker run -d --name todo-e2e-mm --network "$net" -p 8065:8065 \
  -e MM_SQLSETTINGS_DRIVERNAME=postgres \
  -e "MM_SQLSETTINGS_DATASOURCE=postgres://mmuser:mmpass@todo-e2e-db:5432/mattermost?sslmode=disable&connect_timeout=10" \
  -e MM_SERVICESETTINGS_SITEURL="$url" \
  -e MM_TEAMSETTINGS_ENABLEOPENSERVER=true \
  -e MM_PLUGINSETTINGS_ENABLE=true \
  -e MM_PLUGINSETTINGS_ENABLEUPLOADS=true \
  -e MM_SERVICESETTINGS_ENABLEBOTACCOUNTCREATION=true \
  -e MM_SERVICESETTINGS_ENABLEUSERACCESSTOKENS=true \
  -e MM_EMAILSETTINGS_SENDEMAILNOTIFICATIONS=false \
  -e MM_LOGSETTINGS_CONSOLELEVEL=INFO \
  "mattermost/mattermost-team-edition:$tag" > /dev/null

for _ in $(seq 1 90); do
  if curl -fsS "$url/api/v4/system/ping" > /dev/null 2>&1; then break; fi
  sleep 2
done
curl -fsS "$url/api/v4/system/ping" > /dev/null || fail "Mattermost did not start"
server_version="$(curl -fsS -D - -o /dev/null "$url/api/v4/system/ping" | tr -d '\r' | sed -n 's/^[Xx]-[Vv]ersion-[Ii]d: //p')"
echo "server version: $server_version"

# --- REST helpers: every call must succeed; the body is printed for jq-free reading with node ---

api() { # api <token> <method> <path> [json body]
  local token="$1" method="$2" path="$3" body="${4:-}"
  local args=(-fsS -X "$method" -H "Authorization: Bearer $token" -H "X-Requested-With: XMLHttpRequest")
  [ -n "$body" ] && args+=(-H "Content-Type: application/json" -d "$body")
  curl "${args[@]}" "$url$path" || fail "$method $path"
}
field() { # field <json> <js expression over j>
  node -e 'const j = JSON.parse(process.argv[1]); const v = eval(process.argv[2]); if (v === undefined) process.exit(3); console.log(typeof v === "object" ? JSON.stringify(v) : v)' "$1" "$2" \
    || fail "missing $2 in $1"
}
call() { # call <token> <method> <path> <json body> [extra curl args...] -> "<status> <body>"; never fails
  local token="$1" method="$2" path="$3" body="$4"; shift 4
  local out code
  out="$(mktemp)"
  code="$(curl -sS -o "$out" -w '%{http_code}' -X "$method" -H "Authorization: Bearer $token" \
    -H "X-Requested-With: XMLHttpRequest" -H "Content-Type: application/json" "$@" -d "$body" "$url$path")"
  echo "$code $(cat "$out")"
  rm -f "$out"
}
login() { # login <username> -> session token
  curl -fsS -D - -o /dev/null -H "Content-Type: application/json" \
    -d "{\"login_id\":\"$1\",\"password\":\"$password\"}" "$url/api/v4/users/login" \
    | tr -d '\r' | sed -n 's/^[Tt]oken: //p'
}
create_user() { # create_user <username>; the first user becomes the system admin
  curl -fsS -H "Content-Type: application/json" \
    -d "{\"email\":\"$1@example.com\",\"username\":\"$1\",\"password\":\"$password\"}" \
    "$url/api/v4/users" || fail "create user $1"
}

step "creating users, team and channel"
admin_id="$(field "$(create_user admin)" j.id)"
bob_id="$(field "$(create_user bob)" j.id)"
admin="$(login admin)"; [ -n "$admin" ] || fail "admin login"
bob="$(login bob)"; [ -n "$bob" ] || fail "bob login"

team_id="$(field "$(api "$admin" POST /api/v4/teams '{"name":"e2e","display_name":"E2E","type":"O"}')" j.id)"
api "$admin" POST "/api/v4/teams/$team_id/members" "{\"team_id\":\"$team_id\",\"user_id\":\"$bob_id\"}" > /dev/null
channel_id="$(field "$(api "$admin" POST /api/v4/channels "{\"team_id\":\"$team_id\",\"name\":\"todo-e2e\",\"display_name\":\"Todo E2E\",\"type\":\"O\"}")" j.id)"
api "$admin" POST "/api/v4/channels/$channel_id/members" "{\"user_id\":\"$bob_id\"}" > /dev/null

# --- plugin installation ---

step "installing $(basename "$bundle")"
curl -fsS -H "Authorization: Bearer $admin" -H "X-Requested-With: XMLHttpRequest" \
  -F "plugin=@$bundle" -F force=true "$url/api/v4/plugins" > /dev/null || fail "upload rejected"
api "$admin" POST "/api/v4/plugins/$plugin_id/enable" > /dev/null

state=""
for _ in $(seq 1 30); do
  state="$(field "$(api "$admin" GET /api/v4/plugins/statuses)" "(j.find(s => s.plugin_id === '$plugin_id') || {}).state ?? ''")"
  [ "$state" = 2 ] && break
  sleep 2
done
[ "$state" = 2 ] || fail "plugin is not running (state '$state'); see mattermost.log"
echo "plugin running"

bundle_path="$(field "$(api "$admin" GET /api/v4/plugins/webapp)" "(j.find(p => p.id === '$plugin_id') || {}).webapp?.bundle_path")"
# The manifest says /static/<id>/<file>; the web app loads it from /static/plugins/<id>/<file>.
bundle_url="$url/static/plugins/${bundle_path#/static/}"
curl -fsS "$bundle_url" | grep -q registerPlugin || fail "webapp bundle not served at $bundle_url"
api "$admin" GET /api/v4/users/username/shared-todo > /dev/null # the plugin's bot exists

# --- the plugin's API ---

base="/plugins/$plugin_id/api/v1/channels/$channel_id/todos"

step "todos, assignment and subtasks"
parent_id="$(field "$(api "$admin" POST "$base" "{\"message\":\"E2E parent todo\",\"assignee_id\":\"$bob_id\"}")" j.id)"
first_id="$(field "$(api "$admin" POST "$base" "{\"message\":\"E2E first subtask\",\"parent_id\":\"$parent_id\"}")" j.id)"
second_id="$(field "$(api "$bob" POST "$base" "{\"message\":\"E2E second subtask\",\"parent_id\":\"$parent_id\"}")" j.id)"
api "$admin" PATCH "$base/$parent_id" '{"auto_complete":true}' > /dev/null

[ "$(field "$(api "$bob" GET /plugins/$plugin_id/api/v1/assigned)" "j.todos.map(t => t.id).includes('$parent_id')")" = true ] \
  || fail "the parent is not in bob's assigned list"

api "$bob" POST "$base/$first_id/complete" > /dev/null
[ "$(field "$(api "$admin" GET "$base?include_done=true")" "j.todos.find(t => t.id === '$parent_id').status")" = open ] \
  || fail "the parent closed with a subtask still open"
api "$admin" POST "$base/$second_id/complete" > /dev/null
list="$(api "$admin" GET "$base?include_done=true")"
[ "$(field "$list" "j.todos.find(t => t.id === '$parent_id').status")" = done ] || fail "the parent did not close automatically"
[ "$(field "$list" "j.todos.find(t => t.id === '$parent_id').auto_completed")" = true ] || fail "the parent is not marked auto-completed"

api "$bob" POST "$base/$second_id/reopen" > /dev/null
[ "$(field "$(api "$admin" GET "$base?include_done=true")" "j.todos.find(t => t.id === '$parent_id').status")" = open ] \
  || fail "the parent did not reopen with its subtask"

step "slash command"
api "$admin" POST /api/v4/commands/execute "{\"channel_id\":\"$channel_id\",\"command\":\"/todo add @bob E2E from the slash command\"}" > /dev/null
[ "$(field "$(api "$bob" GET "$base")" "j.todos.some(t => t.message === 'E2E from the slash command' && t.assignee_id === '$bob_id')")" = true ] \
  || fail "/todo add did not create an assigned todo"

step "an agent: a bot with its own token"
agent_id="$(field "$(api "$admin" POST /api/v4/bots '{"username":"agent","display_name":"Agent"}')" j.user_id)"
agent="$(field "$(api "$admin" POST "/api/v4/users/$agent_id/tokens" '{"description":"e2e"}')" j.token)"
api "$admin" POST "/api/v4/teams/$team_id/members" "{\"team_id\":\"$team_id\",\"user_id\":\"$agent_id\"}" > /dev/null
api "$admin" POST "/api/v4/channels/$channel_id/members" "{\"user_id\":\"$agent_id\"}" > /dev/null
[ "$(field "$(api "$admin" GET "/plugins/$plugin_id/api/v1/channels/$channel_id/members?term=agent")" "j.some(m => m.id === '$agent_id' && m.is_bot)")" = true ] \
  || fail "the agent is not offered as an assignee"

task_post="$(field "$(api "$admin" POST /api/v4/posts "{\"channel_id\":\"$channel_id\",\"message\":\"Agent, please prepare the E2E release\"}")" j.id)"
batch="/plugins/$plugin_id/api/v1/channels/$channel_id/batch"
tree_body="{\"operations\":[
  {\"op\":\"create\",\"ref\":\"root\",\"message\":\"E2E agent task\",\"assignee_id\":\"$agent_id\",\"auto_complete\":true,\"post_id\":\"$task_post\",\"reply_to_thread\":true,\"external_ref\":\"e2e-task\"},
  {\"op\":\"create\",\"ref\":\"build\",\"parent_ref\":\"root\",\"message\":\"E2E agent build\",\"status\":\"in_progress\"},
  {\"op\":\"create\",\"ref\":\"docs\",\"parent_ref\":\"root\",\"message\":\"E2E agent docs\"}]}"
first="$(call "$agent" POST "$batch" "$tree_body" -H "Idempotency-Key: e2e-tree-1")"
[ "${first%% *}" = 200 ] || fail "batch create: $first"
retry="$(call "$agent" POST "$batch" "$tree_body" -H "Idempotency-Key: e2e-tree-1")"
[ "$retry" = "$first" ] || fail "the retry with the same Idempotency-Key did not replay: $retry"
root_id="$(field "${first#* }" j.refs.root)"
build_id="$(field "${first#* }" j.refs.build)"
docs_id="$(field "${first#* }" j.refs.docs)"
[ "$(field "$(api "$admin" GET "$base?external_ref=e2e-task")" "j.todos.length")" = 1 ] || fail "the retry created a duplicate"

dup="$(call "$agent" POST "$base" '{"message":"again","external_ref":"e2e-task"}')"
[ "${dup%% *}" = 409 ] && [ "$(field "${dup#* }" j.code)" = external_ref_exists ] || fail "duplicate external_ref: $dup"
[ "$(field "${dup#* }" j.todo.id)" = "$root_id" ] || fail "the conflict does not return the existing todo"

[ "$(field "$(api "$agent" GET /plugins/$plugin_id/api/v1/assigned)" "j.todos.map(t => t.id).includes('$root_id')")" = true ] \
  || fail "the agent's assigned list lacks its task"

ok="$(call "$agent" POST "$base/$docs_id/status" '{"status":"blocked","blocked_reason":"waiting for review","expected_revision":1}')"
[ "${ok%% *}" = 200 ] || fail "blocked: $ok"
stale="$(call "$admin" POST "$base/$docs_id/status" '{"status":"done","expected_revision":1}')"
[ "${stale%% *}" = 409 ] && [ "$(field "${stale#* }" j.code)" = revision_mismatch ] || fail "stale expected_revision: $stale"
[ "$(field "${stale#* }" j.todo.blocked_reason)" = "waiting for review" ] || fail "the conflict does not return the current todo"

done_ops="{\"operations\":[{\"op\":\"set_status\",\"todo_id\":\"$docs_id\",\"status\":\"cancelled\"},{\"op\":\"set_status\",\"todo_id\":\"$build_id\",\"status\":\"done\"}]}"
api "$agent" POST "$batch" "$done_ops" > /dev/null
tree="$(api "$agent" GET "$base/$root_id/tree")"
[ "$(field "$tree" "j.todos.length")" = 3 ] || fail "tree: $tree"
[ "$(field "$tree" "j.todos[0].status")" = done ] || fail "the root did not close with its cancelled subtask excluded"
[ "$(field "$tree" "j.todos[0].subtask_count")" = 1 ] || fail "the cancelled subtask is counted"
[ "$(field "$(api "$agent" GET "$base/$root_id/history")" "j.entries.length >= 2")" = true ] || fail "history"

step "permissions"
outsider_id="$(field "$(create_user carol)" j.id)"
api "$admin" POST "/api/v4/teams/$team_id/members" "{\"team_id\":\"$team_id\",\"user_id\":\"$outsider_id\"}" > /dev/null
carol="$(login carol)"
code="$(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $carol" -H "X-Requested-With: XMLHttpRequest" "$url$base")"
[ "$code" = 404 ] || fail "a non-member read the channel's list (HTTP $code)"

# --- the web app in a browser ---

step "web app"
E2E_URL="$url" E2E_TOKEN="$admin" E2E_USER_ID="$admin_id" E2E_TEAM=e2e E2E_CHANNEL=todo-e2e \
  E2E_PLUGIN_ID="$plugin_id" E2E_ARTIFACTS="$artifacts" node "$here/ui.mjs" || fail "web app check"

echo "E2E PASSED: $(basename "$bundle") on Mattermost $server_version"
