package github

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeStubGH writes an executable shell script that stands in for the
// `gh` binary. It dispatches on the full argument list (joined with a
// unit separator to avoid ambiguity around spaces in values like comment
// bodies) so tests never touch a real GitHub repo.
func writeStubGH(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "gh-stub.sh")
	full := "#!/bin/sh\n" + script + "\n"
	if err := os.WriteFile(path, []byte(full), 0o755); err != nil {
		t.Fatalf("write stub gh: %v", err)
	}
	return path
}

func TestMyOpenPRs(t *testing.T) {
	stub := writeStubGH(t, `
if [ "$1" = "pr" ] && [ "$2" = "list" ]; then
  cat <<'EOF'
[
  {"number":42,"title":"Fix off-by-one","headRefName":"fix/x","url":"https://github.com/o/r/pull/42","mergeable":"MERGEABLE","statusCheckRollup":[{"name":"lint","conclusion":"SUCCESS"},{"context":"legacy-ci","state":"pending"}]}
]
EOF
  exit 0
fi
echo "unexpected args: $*" >&2
exit 1
`)
	c := NewClient("owner/repo", WithGHBinary(stub))
	prs, err := c.MyOpenPRs(context.Background())
	if err != nil {
		t.Fatalf("MyOpenPRs: %v", err)
	}
	if len(prs) != 1 {
		t.Fatalf("expected 1 PR, got %d", len(prs))
	}
	pr := prs[0]
	if pr.Number != 42 || pr.Title != "Fix off-by-one" || pr.HeadRefName != "fix/x" || pr.Mergeable != "MERGEABLE" {
		t.Errorf("unexpected PR fields: %+v", pr)
	}
	if len(pr.StatusCheckRollup) != 2 {
		t.Fatalf("expected 2 rollup checks, got %d", len(pr.StatusCheckRollup))
	}
	if pr.StatusCheckRollup[0].Name != "lint" || pr.StatusCheckRollup[0].State != "SUCCESS" {
		t.Errorf("unexpected first check: %+v", pr.StatusCheckRollup[0])
	}
	if pr.StatusCheckRollup[1].Name != "legacy-ci" || pr.StatusCheckRollup[1].State != "PENDING" {
		t.Errorf("expected defensive decode of StatusContext shape, got %+v", pr.StatusCheckRollup[1])
	}
}

func TestPRChecksTeratesNonzeroExitWithValidJSON(t *testing.T) {
	stub := writeStubGH(t, `
if [ "$1" = "pr" ] && [ "$2" = "checks" ]; then
  echo '[{"name":"lint","state":"SUCCESS","link":"https://x/lint"},{"name":"test","state":"FAILURE","link":"https://x/test"}]'
  exit 8
fi
exit 1
`)
	c := NewClient("owner/repo", WithGHBinary(stub))
	checks, err := c.PRChecks(context.Background(), 42)
	if err != nil {
		t.Fatalf("expected PRChecks to tolerate nonzero exit with valid JSON, got error: %v", err)
	}
	if len(checks) != 2 {
		t.Fatalf("expected 2 checks, got %d", len(checks))
	}
	if checks[1].Name != "test" || checks[1].State != "FAILURE" {
		t.Errorf("unexpected check: %+v", checks[1])
	}
}

func TestPRChecksFailsOnGenuineFailure(t *testing.T) {
	stub := writeStubGH(t, `
echo "no pull requests found" >&2
exit 1
`)
	c := NewClient("owner/repo", WithGHBinary(stub))
	_, err := c.PRChecks(context.Background(), 999)
	if err == nil {
		t.Fatal("expected error when gh produces no usable output")
	}
}

func TestPRComments(t *testing.T) {
	stub := writeStubGH(t, `
case "$2" in
  repos/owner/repo/pulls/42/comments)
    echo '[{"id":1,"body":"nit: rename","html_url":"https://x/1","created_at":"2026-01-01T10:00:00Z","user":{"login":"alice"}}]'
    ;;
  repos/owner/repo/issues/42/comments)
    echo '[{"id":2,"body":"LGTM","html_url":"https://x/2","created_at":"2026-01-01T09:00:00Z","user":{"login":"bob"}}]'
    ;;
  *)
    echo "unexpected: $*" >&2
    exit 1
    ;;
esac
`)
	c := NewClient("owner/repo", WithGHBinary(stub))
	comments, err := c.PRComments(context.Background(), 42)
	if err != nil {
		t.Fatalf("PRComments: %v", err)
	}
	if len(comments) != 2 {
		t.Fatalf("expected 2 merged comments, got %d", len(comments))
	}
	// Sorted by created_at ascending: bob (09:00) then alice (10:00).
	if comments[0].Author != "bob" || comments[0].Kind != "issue" {
		t.Errorf("expected bob's issue comment first, got %+v", comments[0])
	}
	if comments[1].Author != "alice" || comments[1].Kind != "review" {
		t.Errorf("expected alice's review comment second, got %+v", comments[1])
	}
}

func TestPostComment(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "posted.txt")
	stub := writeStubGH(t, `
if [ "$1" = "pr" ] && [ "$2" = "comment" ]; then
  echo "$*" > `+"\""+marker+"\""+`
  exit 0
fi
exit 1
`)
	c := NewClient("owner/repo", WithGHBinary(stub))
	if err := c.PostComment(context.Background(), 42, "looks good"); err != nil {
		t.Fatalf("PostComment: %v", err)
	}
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	if want := "pr comment 42 --body looks good -R owner/repo"; string(got) != want+"\n" {
		t.Errorf("unexpected gh invocation: got %q want %q", string(got), want)
	}
}

func TestPostCommentSurfacesStderr(t *testing.T) {
	stub := writeStubGH(t, `
echo "permission denied" >&2
exit 1
`)
	c := NewClient("owner/repo", WithGHBinary(stub))
	err := c.PostComment(context.Background(), 42, "x")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("expected error to include stderr, got: %v", err)
	}
}
