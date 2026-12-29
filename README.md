# todoer

A handwritten todo list for one day at a time. Agents can write to it too.

<https://todoer.atrin.dev>

- **Today** is the main page and holds one list. Drag to put what matters first. Urgent is red.
- **Past** gets the list when the day ends, finished or not. You can bring a todo back to today.
- **Inbox** is where agents put tasks they found in email, Slack, Telegram, Asana and so on. You send the ones you want to today.

Todos can have subitems, notes, a deadline and a project.

You sign in with Bluesky. The app only learns which account you are: it revokes the OAuth tokens right after sign-in. Todos are in Postgres on [silkroad](https://github.com/deep-in-apeirophobia/silkroad), not on the AT Protocol network, where records are public.

## Connect an agent

Make a token at `/agents`, then give the agent the MCP server:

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

Tests need a Postgres where they can create databases:

```sh
TEST_DATABASE_URL=postgres://postgres:dev@127.0.0.1:47933/postgres go test ./...
```

## Deploy it

Merge to `main`, wait for the image workflow, then from an up-to-date `main`:

```sh
ap deploy
```

[`ap.yaml`](ap.yaml) says how it runs. `ALLOWED_DIDS` there is who may sign in. Every table is already keyed by account, so letting other people in means adding their DID, or `*` for everyone.
