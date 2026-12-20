package vcs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIntegrationWorktreeMergeRollbackAndDiffParser(t *testing.T) {
	ctx := context.Background()
	repo := t.TempDir()

	if _, err := RunGit(ctx, repo, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repo, "app.txt"), []byte("line1\nline2\n"), 0o644)
	_, _ = RunGit(ctx, repo, "add", ".")
	_, _ = RunGit(ctx, repo, "commit", "-m", "init")
	initialSHA, _ := HeadSHA(ctx, repo)

	// Create a feature worktree & commit real changes while primary repo stays on main!
	wtDir := filepath.Join(repo, ".worktrees", "issue-core-1")
	if err := EnsureWorktree(ctx, repo, wtDir, "cadence/core-1-feat", "main"); err != nil {
		t.Fatalf("EnsureWorktree: %v", err)
	}
	_ = os.WriteFile(filepath.Join(wtDir, "app.txt"), []byte("line1\nline2-updated\nline3\n"), 0o644)
	_, _ = RunGit(ctx, wtDir, "add", ".")
	_, _ = RunGit(ctx, wtDir, "commit", "-m", "feat: update app.txt")

	// Structured diff parser test.
	rawDiff, err := DiffBranch(ctx, repo, "cadence/core-1-feat", "main")
	if err != nil {
		t.Fatalf("DiffBranch: %v", err)
	}
	parsed := ParseUnifiedDiff(rawDiff)
	if len(parsed) != 1 || parsed[0].Path != "app.txt" || parsed[0].Additions != 2 || parsed[0].Deletions != 1 {
		t.Fatalf("unexpected parsed diff: %+v", parsed)
	}

	// 1. Failing post-merge check MUST atomically leave main untouched at initialSHA!
	_, err = MergeInIntegrationWorktree(ctx, repo, "cadence/core-1-feat", "main", "main", "merge core-1", func(string) error {
		return errors.New("regression test failed")
	})
	if err == nil {
		t.Fatal("expected post-merge failure")
	}
	afterFailSHA, _ := RunGit(ctx, repo, "rev-parse", "refs/heads/main")
	if afterFailSHA != initialSHA {
		t.Fatalf("main ref moved despite failed post-merge gate: got %s want %s", afterFailSHA, initialSHA)
	}

	// 2. Passing post-merge check advances refs/heads/main cleanly even while repo has main checked out!
	mergedSHA, err := MergeInIntegrationWorktree(ctx, repo, "cadence/core-1-feat", "main", "main", "merge core-1", func(intDir string) error {
		b, err := os.ReadFile(filepath.Join(intDir, "app.txt"))
		if err != nil || !strings.Contains(string(b), "line3") {
			return errors.New("merged content missing in integration worktree")
		}
		return nil
	})
	if err != nil || mergedSHA == "" || mergedSHA == initialSHA {
		t.Fatalf("expected clean merge sha, got %q err=%v", mergedSHA, err)
	}
	mainRefSHA, _ := RunGit(ctx, repo, "rev-parse", "refs/heads/main")
	if mainRefSHA != mergedSHA {
		t.Fatalf("refs/heads/main = %s, want %s", mainRefSHA, mergedSHA)
	}

	// 3. Test runner scrubbed env + tail truncation.
	t.Setenv("CADENCE_CREDENTIAL_KEY", "secret-must-not-leak")
	res := DetectAndRunTests(ctx, repo, "env", 5*time.Second)
	if !res.Passed || strings.Contains(res.Output, "secret-must-not-leak") {
		t.Fatalf("test runner leaked secret or failed: %+v", res)
	}
}
