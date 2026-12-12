# DevShopChatBoard

A pretend software shop staffed by AI agents. You give it a prompt and a git repo. The team turns that into a sprint plan, puts tickets on a kanban board, writes the code in branches, reviews it, tests it and hands you pull requests to merge.

The app looks like two things side by side:

- **A kanban board.** One card per ticket, moving from To Do to Done.
- **An email client.** The agents talk by mail: kickoff notes, questions, handoffs, review comments, QA reports and PR announcements. You can read every thread and reply.

> DevShop can plan and run a sprint, publish a static board, and serve a live workspace with a local REST API. The live workspace includes the board, inbox, agent controls, and scheduler. See [todo.md](todo.md) for the remaining work.

## Build and try it

```sh
go build -o devshop.exe ./cmd/devshop     # or -o devshop on macOS/Linux
go test ./...

# in an empty folder:
devshop init --repo <url-or-path> --prompt "Build a small todo API"
devshop card add "Set up the project" --role jr-dev --priority 2
devshop status
```

To act as an agent, set `DEVSHOP_ROLE`, e.g. `DEVSHOP_ROLE=jr-dev devshop card move DS-001 in_progress`.

Run these commands from the DevShop project root to plan a sprint and start taking turns.

```sh
devshop doctor
devshop plan
devshop step
devshop run --rounds 5
devshop status
```

`plan` saves its progress between turns. Run it again to resume after an interruption. Each round follows `rules.turn_order`. A role handles its oldest unread message first, then takes its highest-priority eligible card on a later turn. `run` stops when the team is idle or a round makes no recorded progress. Ctrl+C stops after the current turn.

You can also run one card turn at a time from the DevShop project root.

```sh
devshop doctor
devshop turn jr-dev DS-001
devshop card diff DS-001
devshop turn sr-dev DS-001   # after the card enters review
devshop turn qa DS-001       # after all reviewers approve
devshop merge DS-001         # once QA passes and the PR is ready
```

---

## The team

Agents are known by their role. Each role has a short brief in `roles/<role>.md` that tells the agent how to behave.

| Role          | What it does |
|---------------|--------------|
| `cto`         | Turns your prompt into `plan.md`. Sets the sprint goal and architecture. Reviews `sr-dev` work. Splits cards that keep failing. |
| `sr-dev`      | Breaks the plan into tasks with `cto`. Takes the hard cards. Reviews `jr-dev` work. |
| `jr-dev`      | Takes the smaller, well-defined cards. Asks questions by mail when stuck. |
| `qa`          | Writes automated tests for each card (Playwright for UI, curl scripts for APIs, unit tests in the repo's own framework), runs them, then passes or bounces the card. |
| `dba`         | Owns schema, migrations and queries. Reviews any card that touches data. |
| `sec`         | Reviews cards that touch auth, user input, secrets or dependencies. Adds security risks to the plan. |
| `marketer`    | Writes user-facing copy: README pitch, release notes, UI text. Reviews wording that users will see. |
| `tech-writer` | Keeps docs, README, API docs and CHANGELOG up to date. Docs are part of "done". |

---

## How a sprint works

There is only **one sprint at a time**. A new sprint cannot start until the current one is closed.

### 1. Kickoff

You give the shop a prompt and a git repo (a URL or a local path). The repo is cloned into `workspace/<repo>/`, and a new folder is created under `sprints/`.

### 2. Planning

1. `cto` receives the tracked paths, common project manifests, and the sprint request, then drafts `plan.md` with the goal, scope, architecture, and risks.
2. The rest of the team takes turns commenting on the plan by mail. `dba` covers data, `sec` security, `qa` testability, `tech-writer` docs and `marketer` the user-facing angle. `cto` revises the plan.
3. `cto` and `sr-dev` write `todo.md`, one big list of tasks.
4. `sr-dev` turns each task into a card, with acceptance criteria, a priority and the role that should do it.

From here on, **the cards are the source of truth**. `todo.md` is rebuilt from the cards as a checklist view.

You can read the plan, edit it, and change priorities before the team starts work.

### 3. Work

Agents take turns in rounds. On its turn, each agent handles its oldest unread message or works on its highest-priority eligible card. An agent with nothing to do passes. The board and inbox are republished after every round.

A card moves through these stages:

```
backlog → todo → in_progress → review → qa → pr → done
                     ↑            │      │    │
                     └── changes ─┴──────┴────┘
```

- **in_progress:** devshop creates a branch for the card off `main` (`card/DS-012-login-endpoint`) and checks it out in its own worktree, `workspace/cards/DS-012/`. The dev commits work there.
- **review:** another agent reviews the diff against `main`. `jr-dev` work goes to `sr-dev`, and `sr-dev` work to `cto`. Cards that touch data also go to `dba`; cards that touch security also go to `sec`. Reviewers approve the change or request changes.
- **qa:** `qa` writes test scripts for the card's acceptance criteria and commits them to the same branch, then runs them in the card's worktree. The scripts must pass.
- **pr:** devshop checks that the branch still merges cleanly into `main`, then writes the PR (see below). If the branch no longer merges cleanly, the card goes back to `in_progress` so the dev can bring it up to date with `main`.
- **done:** you merged it.

A card is **done** when its code is reviewed and approved, its QA scripts pass, any docs it affects are updated, and you have merged it into `main`.

Card IDs continue across sprints so their branches and worktree paths stay distinct. A card can start once its prerequisites are done. When a prerequisite is split, all of its replacement cards must be done.

### 4. Failing cards get split

Each rejection, whether from code review or from QA, adds one to the card's `review_failures` count. When the count reaches the limit (default **2**), the card stops. `cto` or `sr-dev` splits it into two or more smaller child cards. The parent card is marked `split`, and its branch is kept for reference.

From the DevShop project root, the command looks like `devshop card split DS-012 "Validate the request" "Document the response"`.

### 5. You stay in charge

- **Priorities:** change a card's `priority`, by editing its YAML or with `devshop priority`. Agents re-read the board every turn, so the change takes effect on the next turn.
- **Mail:** send a message to any role or to the whole team. They read it on their next turn.
- **Scope:** move cards to or from `backlog`.
- **Merge:** you merge every PR yourself.

---

## Pull requests without GitHub

v1 does not use GitHub. A PR is made of three local things:

| Part | Where | What it's for |
|------|-------|---------------|
| **Branch** | `card/DS-012-login-endpoint` in `workspace/<repo>/` | What you merge. |
| **Worktree** | `workspace/cards/DS-012/` | Where the agents did the work. Open it in your editor or run the app from it to try the change. |
| **PR files** | `sprints/<id>/prs/DS-012.md` and `DS-012.patch` | The `.md` has the summary, review and QA results, how to test, and the merge command. The `.patch` is the diff against `main`, shown in the board and inbox for review. |

To merge, either run:

```sh
devshop merge DS-012
```

or merge by hand in the main clone:

```sh
cd workspace/<repo>
git merge --no-ff card/DS-012-login-endpoint
```

`devshop merge` does the same `git merge --no-ff`, then moves the card to `done` and removes its clean worktree. If you merge by hand, `devshop status` notices that the branch is in `main` and does the same cleanup. Git retains worktrees with local changes, and cleanup is retried on subsequent status checks.

**Why a worktree per card:** every card has its own checkout, so half-done work on one card never leaks into another, and QA tests exactly the tree that will be merged. The cost is disk space and setup time: each worktree needs its own `npm install` or Python virtualenv.

---

## Agents run on pi

devshop does not talk to the LLM itself. Every agent turn is a run of [pi](https://docs.pi.dev/latest), a small terminal coding agent. pi gives the agent `read`, `bash`, `edit` and `write` tools and handles the model connection.

For each turn, devshop:

1. Builds a prompt from the role brief, the card YAML, the mail thread for the card, and the diff so far.
2. Runs Pi in the card's worktree or the main clone for planning. CLI turns use JSON mode. Live API jobs use RPC mode for streaming, steering, and stopping.
   ```sh
   pi --mode json --no-session --provider <provider> --model <model> --tools <role tools> "<prompt>"
   ```
3. Saves the JSONL event stream to `sprints/<id>/logs/` so you can see exactly what the agent did.

Turns are stateless (`--no-session`). The card, its history, the mail thread and the git log are the agent's memory. That keeps each prompt small enough for local models.

The default role tools work from the repo. An agent with Bash can fetch a known documentation URL with `curl`.

### Agents act on the board through bash

Agents change the board and send mail by calling the `devshop` CLI from bash. These are the same commands you can run yourself:

```sh
devshop card add --title "Add login endpoint" --role jr-dev --priority 2 --accept "Valid login returns 200"
devshop card show DS-012
devshop card move DS-012 review
devshop review DS-012 approve "Looks good"
devshop review DS-012 changes "Use a constant-time compare"
devshop qa DS-012 pass "4/4 scripts passed"
devshop qa DS-012 fail "login.spec.ts: 401 on valid credentials"
devshop mail send --to sr-dev --thread DS-012 --subject "Question on DS-012" --body "..."
```

devshop runs pi with `DEVSHOP_ROLE`, `DEVSHOP_SPRINT` and `DEVSHOP_CARD` set, so these commands know who is acting. They enforce the rules: a card can't skip review, only an assigned reviewer can approve, and only `qa` can pass QA.

Commits made in a turn are authored as the role (`jr-dev <jr-dev@devshop.local>`), so `git log` shows who did what.

> **Safety:** pi's `bash` tool runs commands with your user account's permissions. The role rules above guard against mistakes, not against a misbehaving model. Only point devshop at repos and machines where that is acceptable.

---

## Requirements

- Go (see `go.mod`)
- [Git 2.38 or newer](https://git-scm.com/docs/git-merge-tree/2.38.0)
- Node.js 22.19 or newer (for pi, JavaScript projects and Playwright)
- Python 3
- Pi with `agent_settled` events in RPC mode for live jobs. [Pi RPC lifecycle](https://docs.pi.dev/latest/rpc#run-lifecycle)
  ```sh
  npm install -g --ignore-scripts @earendil-works/pi-coding-agent
  ```
- **Unsloth** running locally at `http://127.0.0.1:8888/v1`, with a model that supports tool calling. This is the default, and all you need.
- Optional: **OpenRouter** (needs an API key), for roles that need a bigger model than your machine can run
- The Windows desktop client uses the Microsoft Edge WebView2 runtime. The browser client works across platforms. [Go WebView2 bindings](https://github.com/jchv/go-webview2)

---

## Configuration

### pi: the model

**Unsloth:** add the local server to pi's `~/.pi/agent/models.json`:

```json
{
  "providers": {
    "unsloth": {
      "baseUrl": "http://127.0.0.1:8888/v1",
      "api": "openai-completions",
      "apiKey": "$UNSLOTH_API_KEY",
      "models": [
        { "id": "lmstudio-community/gemma-4-E4B-it-GGUF" },
        { "id": "unsloth/Qwen4-35B-A3B-GGUF" }
      ]
    }
  }
}
```

Use a Studio inference API key when Studio requires authorization. Pi can read it from an environment variable by setting `"apiKey": "$UNSLOTH_API_KEY"` in `models.json`. Use a placeholder for a local compatible server that accepts one. The model IDs come from the server's `/v1/models` endpoint. [Pi model configuration](https://docs.pi.dev/latest/models-configuration)

Three things to watch with local models:

- **Context size.** Unsloth limits the context to what fits in VRAM, which can be well below the model's native size (for example 35k tokens instead of 131k). pi's tool definitions, the role brief, the card and the diff all have to fit. This is one reason turns are stateless.
- **Thinking tokens.** Reasoning models think before they answer, and that counts against the output limit. Leave room for it.
- **Model swaps.** If roles use different models and only one fits in memory at a time, switching between them can mean a reload on every turn.

Run `devshop doctor --switch` from the DevShop project root to compare warm and alternating tool-call times for configured Unsloth models. The timing includes Pi startup, model loading, and inference. Enable Model auto-switch in Studio's API settings for automatic swaps. [Unsloth Studio auto-switch settings](https://github.com/unslothai/unsloth/blob/main/studio/backend/routes/settings.py)

**OpenRouter (optional):** it is built into pi. Set `OPENROUTER_API_KEY` in your environment, then run `pi --list-models openrouter` to find a model ID.

### devshop.yaml

This file sits at the root of your devshop project. `devshop init` writes this default if the file is missing:

```yaml
pi:
  command: pi
  provider: unsloth                                # provider name in ~/.pi/agent/models.json
  model: lmstudio-community/gemma-4-E4B-it-GGUF    # default model for every role
  turn_timeout: 10m                                # a turn that runs longer is stopped
  prompt_max_bytes: 16000                          # budget for the prompt built by devshop

rules:
  max_review_failures: 2                           # rejections before a card is split
  base_branch: main
  card_prefix: DS
  turn_order: [cto, sr-dev, jr-dev, dba, sec, qa, tech-writer, marketer]

roles:
  cto:         { tools: [read, grep, find, ls, bash] }
  sr-dev:      { model: unsloth/Qwen4-35B-A3B-GGUF, tools: [read, bash, edit, write] }
  jr-dev:      { model: unsloth/Qwen4-35B-A3B-GGUF, tools: [read, bash, edit, write] }
  qa:          { tools: [read, bash, edit, write] }
  dba:         { tools: [read, bash, edit, write] }
  sec:         { tools: [read, grep, find, ls, bash] }
  marketer:    { tools: [read, bash, edit, write] }
  tech-writer: { tools: [read, bash, edit, write] }
```

Any role can set its own `provider` and `model`. In this default, the dev roles use Qwen4-35B-A3B and everyone else uses the default model. To put a role on OpenRouter, give it `provider: openrouter` and an OpenRouter model ID.

Review-only roles leave out `edit` and `write` so they stay focused on reviewing. They still have `bash`, so this is a nudge, not a lock.

---

## Folder layout

```
<your project dir>/
├── devshop.yaml
├── roles/                       # one brief per role: cto.md, sr-dev.md, ...
├── sprints/
│   └── sprint-001/
│       ├── sprint.yaml          # prompt, repo, goal, status, dates
│       ├── plan.md
│       ├── todo.md
│       ├── cards/
│       │   ├── DS-001.yaml
│       │   └── DS-002.yaml
│       ├── mail/                # one file per message
│       ├── prs/                 # DS-012.md + DS-012.patch
│       ├── qa/                  # test run results per card
│       ├── logs/                # pi JSONL event streams, one per turn
│       └── site/
│           ├── index.html       # the board
│           └── inbox.html       # the mail client
└── workspace/
    ├── <repo-name>/             # main clone, stays on main; you merge here
    └── cards/
        └── DS-012/              # git worktree on branch card/DS-012-...
```

### A card

```yaml
id: DS-012
title: Add login endpoint
type: feature                 # feature | bug | chore | docs | test
status: review                # backlog | todo | in_progress | review | qa | pr | done | blocked | split
priority: 2                   # 1 is highest
assignee: jr-dev
reviewers: [sr-dev, sec]
labels: [api, security]       # used to route reviews: db → dba, security → sec
branch: card/DS-012-login-endpoint
worktree: workspace/cards/DS-012
depends_on: [DS-010]
parent: null                  # set on cards created by a split
review_failures: 1
description: |
  POST /login takes email and password and returns a session token.
acceptance:
  - Valid credentials return 200 and a token
  - Invalid credentials return 401
tests:
  - tests/e2e/login.spec.ts
  - tests/api/login.curl.sh
history:
  - { at: 2026-12-11T15:40:00Z, by: sr-dev, event: created }
  - { at: 2026-12-11T16:05:00Z, by: jr-dev, event: moved, to: in_progress }
  - { at: 2026-12-11T16:30:00Z, by: sr-dev, event: changes_requested }
```

### A message

```yaml
id: 0042
thread: DS-012
from: sr-dev
to: [jr-dev]
cc: [sec]
subject: "Review: DS-012 Add login endpoint"
at: 2026-12-11T16:30:00Z
body: |
  Two things before this can pass:
  1. Passwords are compared with ==. Use a constant-time compare.
  2. No rate limit on failed attempts. sec, can you weigh in?
```

---

## Publish the sprint

Run `devshop publish` from the DevShop project root to rebuild the static board, inbox, and card pages. Open `sprints/<id>/site/index.html` in a browser. Planning and rounds also republish the site and regenerate the sprint's `todo.md` from the cards.

## CLI reference

```sh
devshop init --repo <url-or-path> --prompt "Build a ..."   # clone into workspace/, start sprint-001
devshop plan                      # team writes plan.md, todo.md and the cards
devshop run [--rounds N]          # agents take turns until done or N rounds
devshop step                      # run a single round
devshop status                    # board summary; also picks up branches you merged by hand
devshop doctor [--switch]         # check dependencies and model tool calls
devshop turn jr-dev DS-012        # run one Pi turn on the selected card
devshop priority DS-012 1         # change a card's priority
devshop mail send --to sr-dev ... # message a role (or --to team)
devshop merge DS-012              # merge a PR into main, mark done, remove the worktree
devshop publish                   # rebuild the board, inbox, and card pages
devshop serve                     # serve the interactive workspace and API on loopback
devshop serve --desktop           # open the desktop window or a browser
devshop close                     # end the sprint
```

The agents use `devshop card`, `devshop review`, `devshop qa` and `devshop mail` (see [Agents act on the board through bash](#agents-act-on-the-board-through-bash)).

## Local REST API

From the DevShop project root, run `devshop serve` and open `http://127.0.0.1:8080/app/`. Drag cards between permitted columns or open a card to move it, change its priority, read its patch, or merge its PR. The inbox supports role and card folders, read receipts, and composing replies. The app refreshes as sprint, card, mail, and PR files change on disk.

`devshop serve --desktop` opens the same workspace in WebView2 on Windows and falls back to a browser where needed. The static site is also available at `http://127.0.0.1:8080/` after publishing.

Use `http://127.0.0.1:8080/api/v1` for JSON requests and `--listen 127.0.0.1:9000` to choose a different port. The server reads and updates the same sprint files as the CLI. JSON action requests use `Content-Type: application/json`. The acting role defaults to `user` and can be set with `X-DevShop-Role`.

```sh
curl http://127.0.0.1:8080/api/v1/status
curl -X POST http://127.0.0.1:8080/api/v1/cards/DS-001/review \
  -H 'Content-Type: application/json' -H 'X-DevShop-Role: sr-dev' \
  -d '{"decision":"approve","notes":"Verified the acceptance criteria"}'
```

Paths below are relative to `/api/v1`.

| Method and path | Request or response |
| --- | --- |
| `GET /` | Version and configured roles |
| `GET /sprints`, `GET /sprint`, `GET /status` | Sprint history, active sprint, or board and unread counts |
| `POST /sprints`, `POST /sprint/close` | `{repo, prompt}` or optional `{force}` |
| `GET /sprint/artifacts/{name}` | `plan.md` or `todo.md` as text |
| `GET /cards`, `GET /cards/{id}` | Card list or details. The list accepts `status`, `assignee`, and `label` filters. |
| `POST /cards` | `{title, assignee?, priority?, type?, labels?, reviewers?, depends_on?, parent?, description?, acceptance?, backlog?}` |
| `PATCH /cards/{id}`, `POST /cards/{id}/move` | `{priority}` or `{status, note?, force?}` |
| `POST /cards/{id}/split`, `POST /cards/{id}/merge` | `{children}` with two or more titles, or an empty merge request |
| `POST /cards/{id}/review`, `POST /cards/{id}/qa` | `{decision, notes}`. QA also accepts a `tests` list. |
| `GET /cards/{id}/diff`, `GET /prs`, `GET /prs/{id}`, `GET /prs/{id}/patch` | Committed diff, PR list, Markdown summary, or patch |
| `GET /mail`, `GET /mail/{id}`, `POST /mail/{id}/read` | Mail list, message, or read receipt. List filters are `thread`, `unread=true`, and `all=true`. |
| `POST /mail` | `{to, body, cc?, subject?, thread?}` with role lists for `to` and `cc` |
| `POST /plan`, `POST /step`, `POST /publish` | Run the command with an empty request |
| `POST /run`, `POST /turn`, `POST /doctor` | `{rounds?}`, `{role, card}`, or `{switch?, timeout?}` |
| `GET /jobs`, `GET /jobs/{id}` | Recent live jobs or one job's state |
| `POST /jobs` | Start a live job with `{action, role?, card?, rounds?}`. Actions are `turn`, `step`, `run`, and `plan`. |
| `GET /jobs/{id}/events` | Server-sent events for the job. Reconnect with `Last-Event-ID` to replay retained events. |
| `POST /jobs/{id}/steer`, `POST /jobs/{id}/stop` | Queue a steering `{message}` for the current Pi turn, or stop the job with an empty request |
| `GET /scheduler`, `PATCH /scheduler` | Read scheduler state or change `{paused?, interval?}`. Intervals use Go durations such as `30s` or `2m`. |
| `GET /events` | Server-sent `ready` and `change` notices for edits to sprint files |

The synchronous command routes return after the command finishes. If a synchronous round or planning request disconnects, the current turn finishes and the command stops. Asynchronous jobs continue when a viewer disconnects. Use the job's Stop control to abort a turn. Steering instructions take effect at a Pi tool or turn boundary. [Pi RPC commands](https://docs.pi.dev/latest/rpc-commands)

The scheduler starts paused with a one-minute interval. Each tick picks one eligible role in turn order. It skips a tick while a job holds the turn lock. Pausing leaves an in-flight turn running. Scheduler settings and live job history last for the server session, and full turn logs stay in the sprint folder.

## Try the tiny Node sprint

[The sample API](examples/tiny-node) uses only Node's built-in modules. Run these commands from the DevShopChatBoard source checkout with a built `devshop` on your PATH.

```sh
demo=$(mktemp -d)
mkdir -p "$demo/source" "$demo/shop"
cp examples/tiny-node/* "$demo/source/"
git -C "$demo/source" init -b main
git -C "$demo/source" add .
git -C "$demo/source" -c user.name=DevShop -c user.email=devshop@devshop.local commit -m "Seed the tiny API"
cd "$demo/shop"
devshop init --repo "$demo/source" --prompt 'Create one feature card to add GET /version. Return the version from package.json as JSON, add a Node test, and keep GET /health working.'
```

Configure a tool-capable local model in `devshop.yaml` and Pi, then run these commands from the new DevShop project root.

```sh
devshop doctor
devshop plan
devshop run --rounds 8
devshop status
devshop merge DS-001   # after the card reaches PR
devshop publish
devshop close
```

For a small model, use a single model across roles and allow enough time for the slowest tool call. Planning uses a fixed repo snapshot and validates each response before saving it. If a model returns tool markup or invalid card YAML, run `devshop plan` again to retry the unfinished stage. Developer turns commit changes before requesting review, and QA records the exact checks it runs.

The first pilot used Qwen4 in Unsloth Studio to plan, implement, test, and review the `GET /version` card. Early development turns timed out while inspecting the Windows worktree. A focused brief and longer timeout let the developer finish on retry. An operator verified the agent's commit in QA, merged it, and closed the sprint. Both endpoint tests passed on the merged branch.

A separate QA run used Studio's already-loaded `unsloth/Qwen4-35B-A3B-GGUF` through the live Pi API. Qwen4 ran `node --test`, recorded both endpoint tests passing, and advanced the card to PR. Both tests also passed after the operator merged it.

---

## Roadmap

### v1: CLI + YAML + static HTML

- Go CLI that runs the agents in turns, each turn a headless pi run
- Cards, mail and plans stored as YAML and Markdown on disk, easy to diff and edit by hand
- Board and inbox published as static HTML (Go `html/template`); open them in any browser
- PRs as a branch, a worktree and a patch; you merge them

### v2: REST API + simple client

- `devshop serve` exposes the same sprint data over a local REST API
- A clean, simple client: a board with drag-and-drop cards and priorities, a three-pane inbox, a patch viewer, and a compose box for mailing the team
- Agents run in pi's RPC mode, so the client can show a turn live and let you stop or redirect it
- A cron-style scheduler wakes the next agent on a timer, so work continues without `devshop run` in the foreground. You can pause and resume it from the client
- Shipped as a desktop window using a Go webview library, with the browser as a fallback
- The YAML files on disk stay the source of truth

### v3: Client/server across machines

- One server holds the sprint, the board and the mail
- Clients install on many users' computers. Each one registers what it has (local models, GPU, OS, installed tools)
- The server hands agents and cards to clients. A client works in its own local clone, pushes its branch to a shared remote, and the work is merged back through the normal review → QA → PR flow
- A card is leased to one client at a time, so no two machines work the same card
- Several humans can join the same sprint

---

## Code layout

```
cmd/devshop/        # CLI entry point (user and agent commands)
internal/cli/       # commands, workflow, REST API, live jobs and scheduler
internal/pi/        # Pi JSON and RPC processes and event logs
internal/agent/     # role briefs and prompt construction
internal/board/     # card load/save and the status state machine
internal/mail/      # messages and threads
internal/sprint/    # sprint lifecycle, plan.md and todo.md
internal/gitx/      # git CLI wrapper: clone, worktrees, diff, merge checks
internal/publish/   # HTML rendering
internal/client/    # interactive board, inbox and agent controls
internal/desktop/   # WebView2 and browser launcher
examples/tiny-node/ # sample API for a first sprint
```

---

## Operating defaults

- `pi.turn_timeout` bounds turn duration. `pi.prompt_max_bytes` bounds the generated context. Set response token limits in Pi's model configuration where the provider supports them.
- Planning ends before work starts so you can check the cards. Rounds can continue when a card reaches PR. Merging remains a user action.
- Run agents in worktrees under a trusted account. A worktree isolates Git changes. Use a dedicated account or container when you need operating system isolation for Bash and repository tools.
