package reconciler

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
)

func TestReconcilerEndToEndMergeQueueAndOutcomeRecording(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	// Initialize real local Git repo.
	repo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, repo, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644)
	_, _ = vcs.RunGit(ctx, repo, "add", ".")
	_, _ = vcs.RunGit(ctx, repo, "commit", "-m", "init")

	st, err := store.Open(ctx, filepath.Join(tmp, "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	key, _ := secret.DeriveKey("reconciler-test")
	bus := events.NewBus()
	svc := service.New(st, bus, key)
	u, _ := svc.EnsureLocalUser(ctx)

	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{
		Key:               "REC",
		Name:              "Reconciler Test",
		RootDir:           repo,
		AutonomyMode:      domain.AutonomyFullAuto,
		SeedStarterAgents: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ep, err := svc.CreateEpic(ctx, proj.Key, u.ID, service.CreateEpicInput{Title: "Epic Integration"})
	if err != nil {
		t.Fatal(err)
	}
	iss, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		EpicID:     ep.ID,
		Title:      "Add schema migration and UI",
		Discipline: domain.DisciplineBackend,
		Status:     domain.StatusTodo,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Provision worktree off epic branch & commit migration + UI files to verify StoryShape capture!
	_, _ = vcs.RunGit(ctx, repo, "branch", ep.IntegrationBranch, "main")
	wtDir := filepath.Join(repo, ".worktrees", "issue-rec-1")
	if err := vcs.EnsureWorktree(ctx, repo, wtDir, iss.BranchName, ep.IntegrationBranch); err != nil {
		t.Fatalf("EnsureWorktree: %v", err)
	}
	iss.WorktreePath = wtDir
	if _, err := st.UpdateIssue(ctx, iss, ""); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(wtDir, "migrations"), 0o755)
	_ = os.MkdirAll(filepath.Join(wtDir, "web", "components"), 0o755)
	_ = os.WriteFile(filepath.Join(wtDir, "migrations", "002.sql"), []byte("CREATE TABLE t(id INT);\n"), 0o644)
	_ = os.WriteFile(filepath.Join(wtDir, "web", "components", "Card.tsx"), []byte("export const Card = () => null\n"), 0o644)
	_, _ = vcs.RunGit(ctx, wtDir, "add", ".")
	_, _ = vcs.RunGit(ctx, wtDir, "commit", "-m", "feat: add migration and card")

	// Move issue through Claim -> Submit -> QA PASS (queues merge!).
	if _, err := svc.ClaimIssue(ctx, proj.Key, iss.Key, "marcus-backend"); err != nil {
		t.Fatalf("ClaimIssue: %v", err)
	}
	if _, err := svc.SubmitForReview(ctx, proj.Key, iss.Key, "marcus-backend", "Ready for QA"); err != nil {
		t.Fatalf("SubmitForReview: %v", err)
	}
	approved, err := svc.SubmitQAVerdict(ctx, proj.Key, iss.Key, "sora-qa", "PASS", "Looks great")
	if err != nil || approved.Status != domain.StatusApproved || approved.MergeState != domain.MergeQueued {
		t.Fatalf("expected approved+queued, got %+v err=%v", approved, err)
	}

	// Run Reconciler synchronously for deterministic test!
	rec := New(st, bus, key)
	rec.ProcessProjectOnce(ctx, proj.ID)

	finalIss, err := st.GetIssue(ctx, proj.ID, iss.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finalIss.Status != domain.StatusDone || finalIss.MergeState != domain.MergeMerged || finalIss.MergedSHA == "" {
		t.Fatalf("expected done+merged+sha, got status=%s merge=%s sha=%q", finalIss.Status, finalIss.MergeState, finalIss.MergedSHA)
	}
	if finalIss.ShapeKey != "backend+schema+ui" {
		t.Fatalf("expected StoryShape backend+schema+ui captured pre-cleanup, got %q", finalIss.ShapeKey)
	}
	if finalIss.WorktreePath != "" {
		t.Fatalf("expected stale worktree_path cleared after clean removal, got %q", finalIss.WorktreePath)
	}

	// Verify immutable story_outcomes recorded first_pass_clean = true and real duration_sec >= 1!
	outcomes, err := st.ListStoryOutcomes(ctx, proj.ID)
	if err != nil || len(outcomes) != 1 || !outcomes[0].FirstPassClean || outcomes[0].ShapeKey != "backend+schema+ui" || outcomes[0].DurationSec < 1 {
		t.Fatalf("expected 1 clean story_outcome with duration_sec>=1, got %+v err=%v", outcomes, err)
	}

	// Verify SyncStoryOutcomeTelemetry updates tokens/cost when a QA run exits post-merge.
	if err := st.SyncStoryOutcomeTelemetry(ctx, finalIss.ID, 58342, 0.19); err != nil {
		t.Fatalf("SyncStoryOutcomeTelemetry: %v", err)
	}
	outcomesSynced, err := st.ListStoryOutcomes(ctx, proj.ID)
	if err != nil || len(outcomesSynced) != 1 || outcomesSynced[0].TokensTotal != 58342 || outcomesSynced[0].CostUSD < 0.18 {
		t.Fatalf("expected synced outcome telemetry, got %+v err=%v", outcomesSynced, err)
	}

	// Verify Epic automatically transitioned to integrating after its only story merged!
	epics, _ := st.ListEpics(ctx, proj.ID, proj.Key)
	if len(epics) != 1 || epics[0].Status != "integrating" {
		t.Fatalf("expected epic status integrating, got %+v", epics)
	}

	// Verify story branch merged into epic was cleaned up (even though HEAD is still on main!).
	if _, err := vcs.RunGit(ctx, repo, "rev-parse", "--verify", "refs/heads/"+iss.BranchName); err == nil {
		t.Fatalf("expected merged story branch %q to be deleted", iss.BranchName)
	}

	// Merge consolidated Epic branch into main cleanly via .worktrees/_integration!
	mergedSHA, err := rec.MergeEpicToDefault(ctx, proj, epics[0])
	if err != nil || mergedSHA == "" {
		t.Fatalf("MergeEpicToDefault: sha=%q err=%v", mergedSHA, err)
	}
	mainHead, err := vcs.RunGit(ctx, repo, "rev-parse", "refs/heads/main")
	if err != nil || mainHead != mergedSHA {
		t.Fatalf("expected main ref %q to match mergedSHA %q, err=%v", mainHead, mergedSHA, err)
	}
	// Primary checkout was cleanly on main -> working tree MUST be fast-forwarded with clean git status!
	if _, statErr := os.Stat(filepath.Join(repo, "web", "components", "Card.tsx")); statErr != nil {
		t.Fatalf("expected merged file synced into clean primary main checkout: %v", statErr)
	}
	if dirty, dErr := vcs.HasTrackedChanges(ctx, repo); dErr != nil || dirty {
		t.Fatalf("expected clean git status in primary checkout after epic merge, dirty=%v err=%v", dirty, dErr)
	}
	// Merged epic branch should also be cleaned up automatically.
	if _, err := vcs.RunGit(ctx, repo, "rev-parse", "--verify", "refs/heads/"+ep.IntegrationBranch); err == nil {
		t.Fatalf("expected merged epic branch %q to be deleted", ep.IntegrationBranch)
	}
	epicsAfter, _ := st.ListEpics(ctx, proj.ID, proj.Key)
	if len(epicsAfter) != 1 || epicsAfter[0].Status != "merged" || epicsAfter[0].PRState != "merged" {
		t.Fatalf("expected epic status=merged pr_state=merged, got %+v", epicsAfter)
	}
	// Calling MergeEpicToDefault again is idempotent (even after epic branch cleanup).
	mergedSHA2, err := rec.MergeEpicToDefault(ctx, proj, epicsAfter[0])
	if err != nil || mergedSHA2 != mergedSHA {
		t.Fatalf("expected idempotent second MergeEpicToDefault, got sha=%q err=%v", mergedSHA2, err)
	}
}
