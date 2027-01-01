# todoer

A handwritten todo list for one day at a time. Agents can write to it too.

<https://todoer.atrin.dev>

- **Today** is the main page and holds one list. Drag to put what matters first. Urgent is red.
- **Past** gets the list when the day ends, finished or not. You can bring a todo back to today, or mark it to stay on the list until it is done.
- **Inbox** is where agents put tasks they found in email, Slack, Telegram, Asana and so on. You send the ones you want to today.

Inbox starts grouped by source. You can also sort by project or by the earliest due date, with unassigned or undated tasks last. Search in Inbox or Past looks through titles, notes, steps, projects, sources and agent names. Past searches all days, including those you haven't opened.

Open an unfinished task and check **Agent go-ahead** to let your agents pick it up. Connected agents can call `get_agent_goahead` to find marked tasks across all three lists. Uncheck it to withdraw permission. Finishing a task clears the tag. The tag doesn't start an agent or reserve work for one.

The copy button on an unfinished task or step gives you text to paste to an agent. **Copy with MCP link** names the task and the MCP server, for an agent that is connected: it reads the task with `get_task` and marks it done. **Copy as text** holds the task itself, for any other agent.

On a touch screen, swipe a task left to copy it, or right to delete or dismiss it. Past days only have the copy.

It installs as an app from the browser's menu. Without a connection it opens with the lists as they were last read; changes need a connection.

Each device can turn on notifications in the settings: urgent tasks from agents at once, and at 9 in the morning what is due that day and the next.

Todos can have subitems, notes, a deadline and a project. Each project has its own color. The settings have a download of everything, as JSON or CSV.

## Without signing in

Today works without an account: add, tick, edit, add steps, reorder, delete and undo. The todos are then only in that browser, and go when its site data is cleared. At midnight the unfinished ones stay on the list and the finished ones drop off.

Inbox, Past, the settings, agents and notifications need an account. You sign in with Bluesky, and the todos from that browser then move into the account, onto today's list. Each one stays in the browser until the account has all of it. If that fails, it is tried again.

## Where the todos are

With an account, you choose in the settings, and can change your mind. A move takes everything along.

- **In your Bluesky account**, the default for new accounts. Each todo is a record in an [atproto space](https://atproto.com/guides/spaces) on your own server (PDS). The space's policy lets in you and the apps you allow, nobody else. todoer keeps an OAuth session so that your agents can work while you are away. Bluesky ends it after two years, or after three months without use.
- **On this server**, in Postgres. The app then learns only which account you are, and revokes the OAuth tokens right after sign-in. Accounts whose server does not support spaces start here.

A space is access control, not encryption. The people who run your PDS could read it, and so could whoever runs todoer. Spaces are also new: they have been in public beta since December 2026.

[`lexicons/`](lexicons/dev/atrin/todoer) describes the records, for other apps you let in. They are published in the account that owns the `dev.atrin.todoer` names, which is how Bluesky's permission page knows to say "Todos". After changing one, publish it again with [`scripts/publish-lexicons.mjs`](scripts/publish-lexicons.mjs).

## Connect an agent

**Claude, ChatGPT and other apps with connectors:** add `https://todoer.atrin.dev/mcp` as a custom connector with OAuth. The app sends you here to sign in and allow it. It needs no client ID or secret: todoer is its own OAuth server, and apps identify themselves with a [client ID metadata document](https://modelcontextprotocol.io/specification/latest/basic/authorization/client-registration).

**Anything else:** make a token in the settings, then give the agent the MCP server:

```sh
claude mcp add --transport http todoer https://todoer.atrin.dev/mcp --header "Authorization: Bearer todoer_..."
```

A token reads and writes the todos of the account that made it, and nothing else. Agents that do not speak MCP can use the JSON API with the same token. Its types are in [`web/src/lib/api.ts`](web/src/lib/api.ts).

[`skill/todoer`](skill/todoer/SKILL.md) tells agents how to use the list well. To install it:

```sh
for d in ~/.agents/skills ~/.claude/skills; do ln -sfn "$PWD/skill/todoer" "$d/todoer"; done
```

## Run it

```sh
./scripts/dev.sh                      # the server on http://127.0.0.1:8099, no Bluesky needed
cd web && npm install && npm run dev  # the page, with hot reload
```

The page's tests run with `npm test` in `web/`. The server's need a Postgres where they can create databases:

```sh
TEST_DATABASE_URL=postgres://postgres:dev@127.0.0.1:47933/postgres go test ./...
```

## Deploy it

Merge to `main`, wait for the image workflow, then from an up-to-date `main`:

```sh
ap deploy
```

[`ap.yaml`](ap.yaml) says how it runs. `ALLOWED_DIDS` there is who may sign in. Everyone else can still use Today without an account. Every table is already keyed by account, so letting other people in means adding their DID, or `*` for everyone.
