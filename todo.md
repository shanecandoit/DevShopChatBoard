# DevShopChatBoard: todo

The build plan, in phases. Each phase ends with something you can run. See [README.md](README.md) for the design.

(This is the todo list for building devshop itself, not the `todo.md` that the agents write for a sprint.)

---

## v1: CLI

### Phase 0: Project setup

- [x] Entry point in `cmd/devshop`; `go build ./cmd/devshop` produces the `devshop` binary
- [x] YAML library added to `go.mod`
- [x] `go vet ./...` and `go test ./...` pass

### Phase 1: Sprint, cards and mail on disk

- [x] `devshop.yaml`: load it, fill defaults, reject unknown keys and unknown roles
- [x] Find the project root from any subfolder (walk up to `devshop.yaml`, or use `DEVSHOP_HOME`)
- [x] Acting role comes from `DEVSHOP_ROLE`; it defaults to `user` (you)
- [x] `devshop init --repo <url-or-path> --prompt "..."`: write a default `devshop.yaml` if missing, clone the repo into `workspace/`, create `sprints/sprint-NNN/`, send a kickoff mail to `cto`
- [x] Only one active sprint; `devshop close` ends it (user only; refuses while cards are open unless `--force`)
- [x] Cards: YAML schema, IDs (`DS-001`, ...), safe writes, a history entry for every change
- [x] Card state machine: `backlog → todo → in_progress → review → qa → pr → done`, plus `blocked` and `split`
- [x] `devshop card add | show | list | move`; only the user can `--force` a move the rules don't allow
- [x] `devshop priority <ID> <N>`
- [x] Mail: `devshop mail send | list | show`, `--to team` for everyone, read and unread per role
- [x] `devshop status`: sprint summary, cards by column, your unread mail

### Phase 2: Git worktrees and PRs

- [x] Handle an empty repo by making a first commit on the base branch
- [x] Moving a card to `in_progress` creates branch `card/<ID>-<slug>` off `main` and a worktree at `workspace/cards/<ID>`
- [x] Commits made in a turn are authored as the role (`jr-dev <jr-dev@devshop.local>`)
- [x] `devshop card diff <ID>`: the card's diff against `main`
- [x] Before `pr`, check that the branch merges cleanly (`git merge-tree`); if not, send it back to `in_progress`
- [x] Write PR files: `prs/<ID>.md` (summary, review and QA results, how to test, merge command) and `prs/<ID>.patch`
- [x] `devshop merge <ID>`: `git merge --no-ff` in the main clone, mark the card done, remove the worktree
- [x] `devshop status` notices branches you merged by hand and does the same cleanup

### Phase 3: Workflow rules

- [x] Reviewer routing: `jr-dev` → `sr-dev`, `sr-dev` → `cto`, plus `dba` for `db` cards and `sec` for `security` cards
- [x] `devshop review <ID> approve | changes "notes"`: assigned reviewers only; every reviewer must approve before `qa`
- [x] `devshop qa <ID> pass | fail "notes"`: `qa` only; results saved under `qa/<ID>/`
- [x] Each review and QA result is also sent as mail on the card's thread
- [x] `review_failures` counter; at the limit the card stops, and `cto` and `sr-dev` get mail asking for a split
- [x] `devshop card split <ID>`: create child cards with `parent` set, mark the parent `split`
- [x] `depends_on`: a card can't start until the cards it depends on are done
- [x] Per-command role permissions (who may move, approve, pass, split, close)

### Phase 4: pi runner

- [x] `devshop doctor`: check that git, node, python and pi are installed and that each configured model answers a tool call
- [ ] Find out whether Unsloth Studio loads a requested model on demand, and how long a swap between gemma and Qwen4 takes. If swaps are slow, group turns by model
  - `devshop doctor --switch` measures warm probes and switches in both directions. Actual Gemma and Qwen4 timings are pending a reachable Studio instance with both models configured in Pi.
- [x] Default role briefs in `roles/<role>.md`, written by `init`
- [x] Prompt builder: role brief + card + mail thread + diff + a cheat sheet of `devshop` commands, trimmed to fit the context size
- [x] Run `pi --mode json --no-session --provider --model --tools` in the card's worktree, with `DEVSHOP_*` env vars set and a timeout
- [x] Save each turn's JSONL to `logs/`; print a short summary (tool calls, final text)
- [x] Cope with small-model failures: empty replies, replies that are all thinking, malformed tool calls

### Phase 5: Turn loop and planning

- [x] Work picker: for each role, unread mail first, then the highest-priority card it owns or must review
- [x] `devshop step` (one round) and `devshop run --rounds N`; stop when nobody has work
- [x] `devshop plan`: `cto` drafts `plan.md`, the team comments by mail, `cto` revises, `cto` and `sr-dev` write `todo.md`, `sr-dev` turns it into cards
- [x] Rebuild `todo.md` from the cards after every round
- [x] Ctrl+C stops cleanly after the current turn

### Phase 6: Publish HTML

- [x] Board page: columns, cards with priority, assignee, labels and review failures
- [x] Inbox page: folders by role and by card, a message list, a reading pane
- [x] Card page: history, mail thread, and a patch viewer
- [x] `devshop publish`, and publish automatically after each round

### Phase 7: First real sprint

- [x] Run a full sprint against a small sample repo (for example, a tiny Node API)
  - The `examples/tiny-node` pilot used Qwen4 in Unsloth Studio to plan, implement, and review `GET /version`. Development succeeded after retrying with a focused Windows worktree brief and a longer timeout. An operator verified QA, merged, and closed the sprint. Both endpoint tests passed after merge.
  - A follow-up QA run used the loaded `unsloth/Qwen4-35B-A3B-GGUF` model through the live API. It ran both endpoint tests and recorded QA approval, which advanced the card to PR.
- [x] Tune the role briefs based on what goes wrong
- [x] Settle the open questions in the README

---

## v2: REST API + client

- [x] `devshop serve`: a REST API over the same files (sprint, cards, mail, PRs)
- [x] An endpoint for every CLI action
- [x] Simple client: board with drag-and-drop, inbox, patch viewer, compose box
- [x] Desktop window using a Go webview library, with the browser as a fallback
- [x] Run agents in pi's RPC mode to stream a turn live, and stop or redirect it
- [x] Scheduler: a cron-style job wakes the next agent on an interval; pause and resume from the client
- [x] Watch the files so hand edits show up in the client right away

## v3: Client/server across machines

- [ ] Split the server (sprint, board, mail) from the workers
- [ ] Worker registration: models, GPU, OS, installed tools
- [ ] Card leases that expire, so no two workers take the same card
- [ ] Workers clone the repo, work locally and push branches to a shared remote
- [ ] Auth for users and workers
- [ ] Several humans in one sprint
