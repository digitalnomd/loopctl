# HANDOFF — loopctl runtime

This is the reusable "k9s for agent loops" runtime, built pre-hackathon.
Everything here works end-to-end against synthetic data. **None of it
contains PR-babysitter logic, prompts, or policy** — that's explicitly
reserved for hackathon day. Read this before you start building on top
of it.

## TL;DR — how to run each mode

```bash
# One-time build (also runs via `go run` without this)
make build                       # -> bin/loopctl

# 1. Demo rehearsal: scheduler + TUI against fake executor + fake gh client,
#    zero API spend, zero GitHub dependency, self-seeding synthetic data.
make run-fake                    # == go run ./cmd/loopctl run --fake

# 2. Real mode: scheduler + TUI against the real `claude` and `gh` CLIs.
#    Requires loops to exist first (see `loop add` below).
go run ./cmd/loopctl init                                   # create ~/.loopctl/loopctl.db
go run ./cmd/loopctl loop add --id my-loop --name "My Loop" \
    --kind pr_babysitter --interval 300
go run ./cmd/loopctl run

# 3. Debugging path: run one real `claude -p` iteration in the foreground,
#    events streamed to stdout, no TUI.
go run ./cmd/loopctl exec --prompt "say hi" --timeout 30s
go run ./cmd/loopctl exec --loop my-loop --prompt "..." --repo https://github.com/o/r.git

# 4. Manual GitHub wrapper check.
go run ./cmd/loopctl gh prs --repo owner/name

# 5. Plain-text loop inventory (no TUI).
go run ./cmd/loopctl loop list

# Tests / lint
make test                        # go test -race ./...
make lint                        # golangci-lint if present, else `go vet`

# Demo repo lifecycle (see Milestone 7 section below)
DEMO_REPO=owner/name ./scripts/seed-demo-repo.sh create
DEMO_REPO=owner/name make reset-demo   # == ./scripts/seed-demo-repo.sh reset
```

All `loopctl` subcommands accept a global `--db <path>` flag (default
`~/.loopctl/loopctl.db`). `run --fake` defaults to an in-memory database
instead, unless you pass `--db` explicitly, so demo rehearsal never
touches your real data.

## Where the hackathon-day loop logic plugs in

**The one file to replace:** `internal/loopkinds/pr_babysitter.go`.

```go
const KindPRBabysitter = "pr_babysitter"

func PRBabysitterBuildRequest(_ context.Context, _ store.Loop, _ string) (executor.Request, bool, string, error) {
	return executor.Request{}, true, "not implemented", nil
}
```

This is registered with the scheduler in `cmd/loopctl/cmd_run.go`:

```go
sched.RegisterKind(loopkinds.KindPRBabysitter, loopkinds.PRBabysitterBuildRequest)
```

Right now every tick of a `pr_babysitter` loop is cheaply recorded as a
`SKIPPED` run with reason `"not implemented"`. To build the real loop:

1. Implement `PRBabysitterBuildRequest` to inspect `loop.ConfigJSON`
   (repo, risk-tier knobs, whatever config schema you want — the
   `loops.config_json` column is an opaque blob, there is no DSL to
   fight), call into `internal/github` to gather PR/check/comment state,
   decide what to do, and return a real `executor.Request` (prompt,
   `AllowedTools`, `Timeout`, `MaxCostUSD`).
2. If the action needs a human sign-off, create a `store.Approval` row
   as a side effect of the run (see how `internal/scheduler`'s tests do
   this — approvals must be created **after** the run row exists, i.e.
   from inside `Runner.Run`/`Executor.Run`, not from `BuildRequest`
   itself, since `BuildRequest` runs before the run row is inserted).
3. Everything else — ticking, state transitions, timeout/budget
   enforcement, event streaming, TUI rendering, approval resolution —
   already works and needs no changes.

For real mode, you'll also want to construct a `github.Client` (see
`internal/github/client.go`, `github.NewClient(repo string)`) inside
your `BuildRequest`/execution path; `cmd_run.go` intentionally leaves
`ghClient` as `nil` in real (non-fake) mode since the runtime itself
never calls GitHub directly — only the loop logic does.

## Package tour

```
cmd/loopctl/            CLI entrypoint (cobra): init, loop add/list, exec, run [--fake], gh prs
internal/store/         SQLite persistence: loops, runs, events, approvals (see store.go for the interface)
internal/executor/      Runs one iteration by shelling out to `claude -p ... --output-format stream-json`
internal/executor/fake.go   executor.Fake — scripted event sequences, no claude/API dependency
internal/scheduler/     Per-loop ticker + state machine (IDLE/RUNNING/NEEDS_HUMAN/PAUSED)
internal/loopkinds/     <-- hackathon plugs in here (see above)
internal/github/        Thin `gh` CLI wrappers (MyOpenPRs, PRChecks, PRComments, PostComment) + FakeClient
internal/tui/           Bubble Tea app: root model, views, key handling
internal/tui/views/     Pure rendering helpers (loops table, runs table, run detail transcript, approvals, header, help)
internal/tui/fake/      Synthetic data generator for `run --fake` (3 loops, mixed states, scripted live run, approval flow)
testdata/               Real captured `claude --output-format stream-json` sample (stream_sample.jsonl), used by executor stream-parser tests
scripts/seed-demo-repo.sh   Demo GitHub repo setup/reset for the live hackathon demo
```

## Key design points worth knowing

- **Store is the single source of truth.** The scheduler writes every
  state transition to SQLite immediately; the TUI only ever reads from
  the store (polling, 1s tick for most views, tail-polling via
  `ListEvents(afterID)` for the live transcript). There is no shared
  in-memory state between scheduler and TUI — this is what makes
  `--fake` mode identical code to real mode.
- **Executor does one iteration, never touches loop state.** It creates/
  cleans the workdir, clones fresh if `RepoURL` is set (deliberately no
  persistent-workdir mode), invokes `claude`, streams parsed events into
  `events`, and updates the `runs` row (status/cost/duration/summary).
  Loop state transitions (`IDLE`→`RUNNING`→...) are exclusively the
  scheduler's job.
- **Concurrency: max 1 run in flight per loop.** Overlapping ticks are
  silently suppressed (no run row created). `TriggerNow` (manual) is
  allowed even while `PAUSED`, but not while a run is already in flight.
- **`NEEDS_HUMAN` parking**: after a run completes, the scheduler checks
  `ListPendingApprovals` for that loop. If any are pending, loop state
  becomes `NEEDS_HUMAN`; subsequent ticks are recorded as `SKIPPED`
  ("awaiting approval") until every pending approval for the loop is
  resolved (via the TUI approvals modal, `y`/`n`), at which point the
  next tick returns the loop to `IDLE`.
- **Orphan recovery on `Scheduler.Start`**: any `runs` row stuck in
  `RUNNING` from a previous process crash is marked `FAILED` with error
  `"orphaned by restart"`. Loop states are then reset from the `paused`
  flag and pending-approval state, never left `RUNNING`.
- **Stream parsing is defensive by construction.** Unknown/future
  `claude` stream-json message types are stored as `kind:"system"`
  events rather than dropped or treated as fatal — see
  `internal/executor/stream_parse.go`. If you re-capture a fresh sample
  (`claude -p "..." --output-format stream-json --verbose`), diff it
  against `testdata/stream_sample.jsonl` and adjust the parser/tests as
  needed; the file's provenance is documented in a comment at the top of
  `stream_parse.go`.
- **Replay is plumbing-only, as specified.** The `r` keybinding on the
  runs list and `Scheduler.TriggerNow` with `trigger="replay"` exist and
  work, but it is a manual re-trigger, not deterministic replay with
  captured inputs — that's explicitly hackathon-day work if wanted.

## Deviations from the plan (and why)

- **CLI framework**: used `cobra` (plan allowed either stdlib `flag` or
  cobra) for nicer subcommand help/usage output with negligible added
  complexity.
- **TUI rendering**: for the loops list, hand-rolled the table with
  Lip Gloss instead of `bubbles/table`, to get precise control over
  per-state ANSI coloring and selection highlighting without fighting
  the table component's width/style model. `bubbles/viewport` is used
  for the runs list and run detail transcript, which do need real
  scrolling.
- **Run detail selection + scrolling**: `views.RenderRunDetail` returns
  both the rendered content *and* per-event line offsets, so the root
  model can drive `viewport.SetYOffset` to keep the selected event in
  view while still supporting `viewport`'s native scrolling for
  everything else. This is a small addition on top of the plan's
  suggested `tea.Model`/viewport approach, not a deviation from it.
- **Spinner ticking is conditional**, not free-running: the spinner's
  `tea.Tick` loop only re-arms itself while at least one loop is
  `RUNNING`. This was added after discovering that a free-running
  spinner combined with slow terminal I/O (specifically under
  `expect`-driven PTY testing in a sandboxed dev environment) could
  cause visible render lag. It has no effect on functionality or on a
  real terminal, but it avoids unnecessary redraws.
- **`exec` event tailing** uses a `*int64` cursor plus an explicit
  stop-channel/done-channel handshake (rather than a shared map or bare
  goroutine) so the CLI can guarantee every event is flushed to stdout
  before printing the final summary line, with no data race.
- **`internal/executor` testdata** is a hand-curated fixture
  (`testdata/stream_sample.jsonl`), not the raw captured output. Real
  `claude --output-format stream-json` output was captured first (both
  with and without tool use) to ground the message shapes, then trimmed
  to a representative, readable fixture — including one synthetic
  `foobar_future_type` message specifically to exercise the "unknown
  type → `kind:"system"`, never dropped" defensive-parsing requirement.
  Provenance is documented in a comment at the top of
  `internal/executor/stream_parse.go`.
- **`scripts/seed-demo-repo.sh` was verified without touching real
  GitHub.** Its `gh` calls were validated against a stub `gh` script (a
  case-statement shell script matching exact argument patterns) backed
  by a local bare git repo standing in for the GitHub remote — not
  against a live scratch repo. This exercised the full `create` →
  `create` (idempotency) → `reset` → `reset` (idempotency) sequence,
  confirmed the planted bugs actually break `flake8`/`pytest` as
  intended (verified by running both tools against both branches), and
  confirmed exit codes and log output. **Recommend one live dry run
  against a real scratch repo before the actual event**, since a stub
  can't catch every real `gh`/GitHub-API quirk (rate limits, auth
  edge cases, etc).
- **Milestone 6 "hang" investigation**: during PTY-driven TUI testing
  under `expect` in this sandboxed environment, the run-detail view
  appeared to stall for ~11-14s before showing events. This was
  root-caused to `bubbletea`'s renderer blocking on `io.Writer.Write`
  due to PTY backpressure from the slow-consuming `expect` process — an
  artifact of the sandboxed test harness, not an application bug.
  Verified by benchmarking `views.RenderRunDetail` in isolation
  (~590µs for a full transcript) and by fixing the *actual* minor
  inefficiency found along the way (the free-running spinner mentioned
  above). No code path in the shipped runtime blocks on terminal I/O
  outside of bubbletea's own render loop.
- **No `.gitignore` existed in the starting repo** — added one covering
  `bin/`, local SQLite files, and Go build/test caches, since none of
  those should be committed.

## What's deliberately NOT here (per the plan's scope)

- PR babysitter prompt, risk-tier policy, escalation triggers, and
  comment-reply drafting — `internal/loopkinds/pr_babysitter.go` is the
  stub.
- Any generic loop-definition schema/DSL beyond the `loops.config_json`
  blob.
- Deterministic replay-with-captured-inputs (keybinding + `TriggerNow`
  plumbing only).
- Multi-repo, multi-user, auth, packaging/releases, config files.
- Any GitHub write operation beyond `PostComment` (no merges, no
  force-pushes to real branches — `seed-demo-repo.sh`'s force-pushes
  are to the disposable demo branch only, never to `main`).

## Sanity-check commands for hackathon morning

```bash
make test                                   # should be green, -race clean
make run-fake                               # TUI boots with 3 loops, live run, approval flow
DEMO_REPO=<org>/<demo-repo> ./scripts/seed-demo-repo.sh create
DEMO_REPO=<org>/<demo-repo> ./scripts/seed-demo-repo.sh reset   # re-run as many times as needed
```
