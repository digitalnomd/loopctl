#!/usr/bin/env bash
#
# seed-demo-repo.sh — prepares the hackathon demo repository for the
# PR-babysitter loop.
#
# Usage:
#   DEMO_REPO=owner/name ./scripts/seed-demo-repo.sh create
#   DEMO_REPO=owner/name ./scripts/seed-demo-repo.sh reset
#
# `create` creates (or reuses) $DEMO_REPO, pushes a clean, working Python
# project with CI to main, then opens a PR from a demo branch that plants
# exactly three problems for the loop to find:
#   1. a lint violation (flake8)
#   2. a failing unit test caused by an off-by-one bug in source
#   3. a TODO marker where the human plants a reviewer nitpick comment
#      during the live demo
#
# `reset` force-pushes the same broken demo branch content again (and
# reopens/recreates the PR if needed), so the demo can be re-run from a
# known-broken state as many times as needed.
#
# Requires: git, gh (authenticated: `gh auth status`).
#
# Idempotent: safe to run `create` or `reset` repeatedly.

set -euo pipefail

# ---------------------------------------------------------------------------
# Config
# ---------------------------------------------------------------------------

DEMO_REPO="${DEMO_REPO:-}"
DEMO_BRANCH="${DEMO_BRANCH:-demo/pr-babysitter}"
DEMO_BASE_BRANCH="${DEMO_BASE_BRANCH:-main}"
PR_TITLE="${PR_TITLE:-Add range summing helper}"

# ---------------------------------------------------------------------------
# Logging / error handling
# ---------------------------------------------------------------------------

log()  { printf '\033[1;36m[seed-demo-repo]\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m[seed-demo-repo] WARN:\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31m[seed-demo-repo] ERROR:\033[0m %s\n' "$*" >&2; exit 1; }

trap 'die "failed at line $LINENO (see output above)"' ERR

WORKDIR=""
cleanup() {
	if [[ -n "$WORKDIR" && -d "$WORKDIR" ]]; then
		rm -rf "$WORKDIR"
	fi
}
trap cleanup EXIT

# ---------------------------------------------------------------------------
# Preflight checks
# ---------------------------------------------------------------------------

require_bin() {
	command -v "$1" >/dev/null 2>&1 || die "required command not found: $1"
}

preflight() {
	require_bin git
	require_bin gh
	[[ -n "$DEMO_REPO" ]] || die "DEMO_REPO env var must be set, e.g. DEMO_REPO=my-org/loop-demo"
	[[ "$DEMO_REPO" == */* ]] || die "DEMO_REPO must be in 'owner/name' form, got: $DEMO_REPO"
	gh auth status >/dev/null 2>&1 || die "gh is not authenticated; run 'gh auth login' first"
	log "preflight OK (repo=$DEMO_REPO, branch=$DEMO_BRANCH)"
}

# ---------------------------------------------------------------------------
# Repo bootstrap
# ---------------------------------------------------------------------------

repo_exists() {
	gh repo view "$DEMO_REPO" >/dev/null 2>&1
}

ensure_repo() {
	if repo_exists; then
		log "repo $DEMO_REPO already exists, reusing it"
	else
		log "creating repo $DEMO_REPO"
		gh repo create "$DEMO_REPO" --public --description "loopctl PR-babysitter demo repo" >/dev/null
	fi
}

clone_repo() {
	WORKDIR="$(mktemp -d -t seed-demo-repo)"
	log "cloning into $WORKDIR"
	gh repo clone "$DEMO_REPO" "$WORKDIR" -- -q 2>/dev/null || {
		# repo has no commits yet; `gh repo clone` still works for empty repos,
		# but guard with an explicit init fallback just in case.
		git clone "https://github.com/$DEMO_REPO.git" "$WORKDIR" -q
	}
}

# ---------------------------------------------------------------------------
# Project content
# ---------------------------------------------------------------------------

write_clean_project() {
	local dir="$1"

	mkdir -p "$dir/.github/workflows"

	cat > "$dir/README.md" <<'EOF'
# loop-demo

A tiny Python project used as the live-demo target for the `loopctl`
PR-babysitter loop. Don't overthink it — it exists purely to have a CI
pipeline, a lint check, and a test suite that can be broken on demand by
`scripts/seed-demo-repo.sh`.
EOF

	cat > "$dir/rangesum.py" <<'EOF'
"""A tiny, deliberately boring module: sum an inclusive integer range."""


def sum_range(start: int, end: int) -> int:
    """Return the sum of all integers from start to end, inclusive."""
    return sum(range(start, end + 1))
EOF

	cat > "$dir/test_rangesum.py" <<'EOF'
from rangesum import sum_range


def test_sum_range_inclusive():
    assert sum_range(1, 5) == 15


def test_sum_range_single():
    assert sum_range(3, 3) == 3
EOF

	cat > "$dir/.github/workflows/ci.yml" <<'EOF'
name: CI

on:
  push:
    branches: [main]
  pull_request:

jobs:
  lint-and-test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-python@v5
        with:
          python-version: "3.12"
      - name: install dependencies
        run: pip install flake8 pytest
      - name: lint
        run: flake8 --max-line-length=100 .
      - name: test
        run: pytest -v
EOF
}

# Plants the three demo problems on top of the clean project:
#   1. lint violation: an unused import in rangesum.py
#   2. failing test: off-by-one bug (range no longer inclusive)
#   3. TODO marker for the human to plant a reviewer nitpick comment on
plant_problems() {
	local dir="$1"

	cat > "$dir/rangesum.py" <<'EOF'
"""A tiny, deliberately boring module: sum an inclusive integer range."""
import os


def sum_range(start: int, end: int) -> int:
    """Return the sum of all integers from start to end, inclusive."""
    # TODO: double check this handles the inclusive upper bound correctly
    return sum(range(start, end))
EOF
}

# ---------------------------------------------------------------------------
# Git plumbing
# ---------------------------------------------------------------------------

configure_git_identity() {
	local dir="$1"
	if ! git -C "$dir" config user.email >/dev/null 2>&1; then
		git -C "$dir" config user.email "loopctl-demo@example.com"
		git -C "$dir" config user.name "loopctl demo seeder"
	fi
}

push_main() {
	local dir="$1"
	write_clean_project "$dir"
	pushd "$dir" >/dev/null
	git add -A
	if git diff --cached --quiet; then
		log "main branch already up to date, nothing to commit"
	else
		git commit -q -m "Seed clean demo project (rangesum + CI)"
		log "pushing clean project to $DEMO_BASE_BRANCH"
		git push -q -u origin "HEAD:$DEMO_BASE_BRANCH"
	fi
	popd >/dev/null
}

force_push_broken_branch() {
	local dir="$1"
	pushd "$dir" >/dev/null
	git fetch -q origin "$DEMO_BASE_BRANCH"
	git checkout -q -B "$DEMO_BRANCH" "origin/$DEMO_BASE_BRANCH"
	plant_problems "$dir"
	git add -A
	git commit -q -m "Plant demo bugs: lint violation + off-by-one + TODO" --allow-empty
	log "force-pushing broken demo branch $DEMO_BRANCH"
	git push -q --force -u origin "$DEMO_BRANCH"
	popd >/dev/null
}

ensure_pr() {
	local existing
	existing="$(gh pr list --repo "$DEMO_REPO" --head "$DEMO_BRANCH" --state all --json number,state --jq '.[0]' 2>/dev/null || true)"

	if [[ -z "$existing" || "$existing" == "null" ]]; then
		log "creating PR for $DEMO_BRANCH"
		gh pr create --repo "$DEMO_REPO" \
			--base "$DEMO_BASE_BRANCH" \
			--head "$DEMO_BRANCH" \
			--title "$PR_TITLE" \
			--body "$(pr_body)" >/dev/null
		return
	fi

	local number state
	number="$(echo "$existing" | jq -r '.number' 2>/dev/null || true)"
	state="$(echo "$existing" | jq -r '.state' 2>/dev/null || true)"

	if [[ -z "$number" ]]; then
		# jq not available: fall back to gh's own filtering.
		number="$(gh pr list --repo "$DEMO_REPO" --head "$DEMO_BRANCH" --state all --json number --jq '.[0].number' 2>/dev/null || true)"
	fi

	if [[ "$state" == "CLOSED" || "$state" == "MERGED" ]]; then
		log "reopening PR #$number"
		gh pr reopen --repo "$DEMO_REPO" "$number" >/dev/null 2>&1 || {
			warn "could not reopen PR #$number (state=$state), creating a new one"
			gh pr create --repo "$DEMO_REPO" \
				--base "$DEMO_BASE_BRANCH" \
				--head "$DEMO_BRANCH" \
				--title "$PR_TITLE" \
				--body "$(pr_body)" >/dev/null
		}
	else
		log "PR #$number already open for $DEMO_BRANCH, branch content refreshed by force-push"
	fi
}

pr_body() {
	cat <<'EOF'
Adds a small helper for summing an inclusive integer range.

(This PR is seeded by `scripts/seed-demo-repo.sh` for the loopctl
PR-babysitter demo. It intentionally contains a lint violation, a failing
test, and a TODO marker for a human reviewer nitpick.)
EOF
}

# ---------------------------------------------------------------------------
# Commands
# ---------------------------------------------------------------------------

cmd_create() {
	preflight
	ensure_repo
	clone_repo
	configure_git_identity "$WORKDIR"
	push_main "$WORKDIR"
	force_push_broken_branch "$WORKDIR"
	ensure_pr
	log "demo repo ready: https://github.com/$DEMO_REPO/tree/$DEMO_BRANCH"
}

cmd_reset() {
	preflight
	repo_exists || die "repo $DEMO_REPO does not exist yet; run 'create' first"
	clone_repo
	configure_git_identity "$WORKDIR"
	force_push_broken_branch "$WORKDIR"
	ensure_pr
	log "demo branch $DEMO_BRANCH reset to the broken state"
}

usage() {
	cat <<EOF
Usage: DEMO_REPO=owner/name $0 <create|reset>

  create   Create (or reuse) \$DEMO_REPO, push a clean main branch with CI,
           and open a PR from '$DEMO_BRANCH' containing three planted bugs.
  reset    Force the '$DEMO_BRANCH' branch back to the broken state and
           re-push, reopening the PR if it was closed/merged.

Env vars:
  DEMO_REPO         required, "owner/name"
  DEMO_BRANCH       optional, default "$DEMO_BRANCH"
  DEMO_BASE_BRANCH  optional, default "$DEMO_BASE_BRANCH"
EOF
}

main() {
	local cmd="${1:-}"
	case "$cmd" in
		create) cmd_create ;;
		reset)  cmd_reset ;;
		*)      usage; exit 1 ;;
	esac
}

main "$@"
