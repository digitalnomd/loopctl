# loopctl

`loopctl` is "k9s for agent loops" — a terminal-native control plane for
running and supervising recurring AI agent jobs. Each **loop** ticks on an
interval, hands a prompt to a headless [`claude`](https://docs.claude.com/en/docs/claude-code)
CLI invocation, streams its structured output into a local SQLite database,
and surfaces run history, cost, and status in a `bubbletea` TUI.

The runtime (scheduler, executor, storage, TUI) is loop-kind agnostic. What
a given loop actually *does* each tick — building the prompt, deciding
whether to skip, pausing for human approval — is supplied by a small
`BuildRequest` function registered per "kind" (see
[`internal/loopkinds`](internal/loopkinds)). The only kind currently wired
up, `pr_babysitter`, is an intentional stub: it's the seam meant to be
filled in with real logic (inspect a PR, fix CI failures, respond to review
comments, etc.).

## Requirements

- Go 1.25+
- [`claude`](https://docs.claude.com/en/docs/claude-code) CLI on your `PATH` (only needed for real, non-`--fake` runs)
- [`gh`](https://cli.github.com/) CLI, authenticated (only needed for GitHub-backed loops / demo seeding)

## Quickstart

```bash
git clone <this-repo>
cd loopctl
make build          # -> bin/loopctl
```

The fastest way to kick the tires is the fake/demo mode, which needs none
of the above CLIs and spends no API budget:

```bash
make run-fake
# equivalent to: go run ./cmd/loopctl run --fake
```

This boots the scheduler against synthetic loops/runs (`executor.Fake` +
`github.FakeClient`) and opens the TUI. Useful keys:

| Screen     | Keys |
|------------|------|
| Loops list | `enter` open runs · `p` pause/resume · `t` trigger now · `a` approvals · `?` help · `q` quit |
| Runs list  | `enter` open run detail · `esc` back · `r` replay · `a` approvals |
| Run detail | `f` toggle follow · `enter` expand/collapse event · `esc` back |

To run for real, initialize a database and register at least one loop:

```bash
bin/loopctl init
bin/loopctl loop add --id my-loop --name "My Loop" --kind pr_babysitter --interval 300 \
  --config '{"repo":"owner/name"}'
bin/loopctl run
```

`loop add` is upsert-by-`--id`, so re-running it edits an existing loop
in place. `loop list` prints a plain-text table (id, state, interval,
last run, 24h cost, etc.) for scripting or a quick look outside the TUI.

## Example usage

Run a single iteration in the foreground without the TUI — handy for
debugging a prompt or checking the `claude` invocation actually works:

```bash
bin/loopctl exec --prompt "Summarize the open issues in this repo" --timeout 30s
```

Point it at a real repo, cap spend, and stream events live:

```bash
bin/loopctl exec \
  --loop my-loop \
  --repo https://github.com/owner/name.git \
  --prompt "Fix the failing CI check on the open PR" \
  --allowed-tools "Bash,Edit,Read" \
  --budget 1.50 \
  --timeout 5m
```

Poke the GitHub wrapper directly:

```bash
bin/loopctl gh prs --repo owner/name
```

Spin up (or reset) a disposable demo repo with planted bugs — a lint
violation, a failing test, and a review-nitpick TODO — for exercising the
PR-babysitter loop end to end:

```bash
DEMO_REPO=my-org/loop-demo ./scripts/seed-demo-repo.sh create
make reset-demo   # re-plant the same bugs for another demo run
```

## Use cases

`loopctl` is aimed at long-running, semi-autonomous agent jobs that a human
wants to supervise rather than babysit line-by-line. Anything you'd
otherwise cron a script for — but where the work each tick needs judgment,
not just commands — is a candidate loop.

**Keeping PRs moving**

- **PR babysitting** — poll an open PR, fix lint/test failures, rebase on
  conflicts, and draft replies to review comments, parking for human
  approval before anything risky like a force-push (the intended use of
  the `pr_babysitter` stub).
- **CI flake hunting** — watch for red builds on main, distinguish real
  breakage from flakes, retry or bisect, and open an issue with findings
  when a test is genuinely flaky.
- **Merge-queue shepherding** — keep a stack of dependent branches rebased
  and green as their bases move.

**Recurring repo maintenance**

- **Dependency bumps** — try the upgrade, run the tests, and open a PR
  only when everything passes; skip cheaply when nothing is outdated.
- **Issue triage sweeps** — label, deduplicate, ask reporters for missing
  reproduction steps, and close stale issues on a nightly schedule
  (`examples/nightlytriage/` is a template for exactly this).
- **Docs and changelog sync** — notice merged changes that touched public
  APIs and draft the matching docs or changelog updates.
- **Code-health patrol** — sweep for new TODOs, dead code, or lint-rule
  candidates, and file small cleanup PRs one at a time.

**Watching things that drift**

- **Security-alert triage** — check new Dependabot/audit alerts each tick,
  assess whether the vulnerable path is actually reachable, and escalate
  to a human via the approvals inbox rather than auto-patching blindly.
- **Environment drift checks** — compare configs, schemas, or IaC state
  against the repo and raise a run with a diff when they disagree.

**Operating the fleet**

- **Cost- and time-bounded experiments** — `--budget` and `--timeout` are
  enforced by the executor (it kills the run), so letting an agent loop
  run unattended can't produce an open-ended bill.
- **One dashboard for many jobs** — one ticker per loop, overlap
  suppression, an approvals inbox, and per-loop cost/run history in a
  single TUI; pause a misbehaving loop with a keystroke while the rest
  keep running.
- **Auditable transcripts** — every run's full event stream (text, tool
  calls, diffs, cost) is persisted in SQLite, so you can reconstruct what
  an agent did and why, days later.

## Architecture at a glance

```
cmd/loopctl        CLI entrypoints (init, loop, run, exec, gh)
internal/scheduler Per-loop ticker + state machine (IDLE/RUNNING/NEEDS_HUMAN/PAUSED)
internal/executor  Shells out to `claude`, parses stream-json, enforces timeout/budget
internal/loopkinds Loop-kind -> BuildRequest registry (prompt construction, policy)
internal/github    Thin wrapper around the `gh` CLI
internal/store     SQLite persistence (loops, runs, events, approvals)
internal/tui       bubbletea TUI (loops/runs/run-detail screens, approvals modal)
```

The scheduler is deliberately "dumb": it owns overlap suppression, pause
state, and approval parking, but knows nothing about prompts or policy.
All of that lives behind `BuildRequest`, so new loop kinds are additive —
implement the function, register it with `sched.RegisterKind(...)`, done.

## Building your own loop

A loop kind is one function. Each tick, the scheduler calls it with the
loop's row from the database (including its `ConfigJSON`) and a fresh run
ID, and it returns either a request for the executor or a decision to skip:

```go
type BuildRequest func(ctx context.Context, loop store.Loop, runID string) (
    req executor.Request, // prompt, allowed tools, timeout, budget, repo/workdir
    skip bool,            // true = record a cheap SKIPPED run, don't invoke claude
    skipReason string,    // shown in the runs list when skipped
    err error,            // treated as a skip with err.Error() as the reason
)
```

The runtime handles everything else: tickers with jitter, max one run in
flight per loop, pause/resume, crash recovery, cost/duration accounting,
and parking the loop in `NEEDS_HUMAN` while approvals are pending.

A complete, compilable template lives in
[`examples/nightlytriage/`](examples/nightlytriage/nightlytriage.go) — a
"nightly issue triage" kind showing config parsing, the cheap-skip
pattern, prompt/tool/budget setup, and a human-approval gate.

### Steps

1. **Copy the template** from `examples/nightlytriage/` into
   `internal/loopkinds/` (or keep it as its own package) and rename the
   kind, config, and prompt to suit. Parse whatever you need out of
   `loop.ConfigJSON` — the runtime treats it as an opaque JSON blob.
2. **Register the kind** in `newRunCmd` in `cmd/loopctl/cmd_run.go`,
   next to the existing registration:

```go
sched.RegisterKind(nightlytriage.Kind, nightlytriage.BuildRequest)
```

3. **Add a loop instance** using your kind string and config:

```bash
bin/loopctl loop add --id triage-myrepo --name "Nightly triage" \
  --kind nightly_triage --interval 3600 \
  --config '{"repo":"https://github.com/owner/name.git","label":"bug"}'
```

4. **Iterate with `loopctl exec`** before trusting the schedule — it runs
   one iteration in the foreground and prints the event stream, so you can
   tune the prompt and tool allowlist cheaply.

### Human-in-the-loop gates

If your loop should pause before doing something risky, create a pending
`store.Approval` (see `RequestHumanApproval` in the example). While it is
pending the scheduler parks the loop in `NEEDS_HUMAN` and skips further
ticks; a human resolves it from the TUI's approvals modal (`a`, then
`y`/`n`), after which ticking resumes.

`internal/loopkinds/pr_babysitter.go` is the in-tree registration point
(currently a stub that always skips) — replacing its body with real PR
logic is the intended first exercise.

## Development

```bash
make test   # go test -race ./...
make lint   # golangci-lint if present, else go vet
```

## Future work

- Implement `PRBabysitterBuildRequest` for real: fetch PR state via
  `internal/github`, build a prompt from CI status/review comments, and
  wire in risk-tier policy (auto-fix lint vs. require approval for
  force-pushes, etc.).
- Add more loop kinds beyond PR babysitting (issue triage, dependency
  updates, doc sync) to prove out the `BuildRequest` seam.
- Persist and surface approval *decisions* (who approved what, when) —
  currently only pending approvals are modeled.
- Replay-with-same-inputs: `TriggerReplay` today just re-runs the loop's
  current `BuildRequest` output, not the original run's exact inputs.
- Notifications (Slack/webhook) when a loop enters `NEEDS_HUMAN` or a run
  fails, so the TUI isn't the only way to notice.
- Multi-repo / multi-tenant loops, and a config-file based alternative to
  `loop add` flags for bulk-defining loops.
- Web or read-only remote view of the same SQLite store, for
  glanceable status outside a terminal.
