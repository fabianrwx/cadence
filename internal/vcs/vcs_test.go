package vcs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCurrentBranchDetachedHEADAndClassification(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := t.TempDir()

	if _, err := RunGit(ctx, repo, "init", "-b", "main"); err != nil {
		t.Fatalf("git init: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RunGit(ctx, repo, "add", "."); err != nil {
		t.Fatal(err)
	}
	if _, err := RunGit(ctx, repo, "commit", "-m", "init"); err != nil {
		t.Fatal(err)
	}

	br, err := CurrentBranch(ctx, repo)
	if err != nil || br != "main" {
		t.Fatalf("expected main, got %q err=%v", br, err)
	}

	// Empty feature branch should fail handoff guard and classify as empty.
	if _, err := RunGit(ctx, repo, "branch", "cadence/core-1-empty"); err != nil {
		t.Fatal(err)
	}
	if _, rejected := CheckHandoffBranch(ctx, repo, "cadence/core-1-empty", "main"); !rejected {
		t.Fatal("expected empty branch to be rejected by CheckHandoffBranch")
	}
	state, err := ClassifyBranchIntegration(ctx, repo, "cadence/core-1-empty", "main")
	if err != nil || state != IntegrationEmpty {
		t.Fatalf("expected IntegrationEmpty, got %q err=%v", state, err)
	}

	// Detached HEAD must return ErrDetachedHEAD (not "main"!).
	sha, err := HeadSHA(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RunGit(ctx, repo, "checkout", "--detach", sha); err != nil {
		t.Fatal(err)
	}
	if _, err := CurrentBranch(ctx, repo); !errors.Is(err, ErrDetachedHEAD) {
		t.Fatalf("expected ErrDetachedHEAD, got %v", err)
	}
}
