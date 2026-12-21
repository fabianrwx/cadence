package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/runner"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
)

func TestDeterministicPreQAGateSkipsQAOnFailureAndPassesOnGreen(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "preqa.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	bus := events.NewBus()
	key, _ := secret.DeriveKey("preqa-key")
	svc := service.New(st, bus, key)
	u, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatal(err)
	}

	workDir := t.TempDir()
	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{
		Key:               "PQA",
		Name:              "Pre-QA Gate Test",
		RootDir:           workDir,
		AutonomyMode:      domain.AutonomyRiskGated,
		SeedStarterAgents: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Configure a deterministic failing test command.
	failCmd := "echo 'FAIL: TestBillingIdempotency' && exit 1"
	if _, err := svc.UpdateProject(ctx, proj.Key, service.UpdateProjectInput{TestCommand: &failCmd}); err != nil {
		t.Fatal(err)
	}

	agents, err := st.ListAgents(ctx, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	var devID string
	for _, a := range agents {
		if a.Handle == "marcus-backend" {
			devID = a.ID
		}
	}

	iss, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		Title:           "Verify deterministic Pre-QA gate",
		Status:          domain.StatusInProgress,
		AssignedAgentID: devID,
	})
	if err != nil {
		t.Fatal(err)
	}

	recRunner := newRecordingRunner()
	mgr := runner.NewManager(st, bus, recRunner)
	orch := New(st, bus, mgr, recRunner, "http://127.0.0.1:8080")
	orch.Start(ctx)

	// Transition issue into in_review -> Pre-QA Gate MUST fail, skip QA reviewer,
	// bounce back to in_progress, and automatically wake marcus-backend with exact output!
	inRev := domain.StatusInReview
	if _, err := svc.UpdateIssue(ctx, proj.Key, iss.Key, u.ID, service.UpdateIssueInput{Status: &inRev}); err != nil {
		t.Fatal(err)
	}

	reworkReq := recRunner.waitReq(t, func(r runner.RunRequest) bool {
		return r.AgentHandle == "marcus-backend" && strings.Contains(r.Prompt, "FAIL: TestBillingIdempotency")
	})
	if reworkReq.IssueKey != iss.Key {
		t.Fatalf("unexpected rework request: %+v", reworkReq)
	}

	// Confirm ZERO QA reviewer runs were wasted!
	recRunner.mu.Lock()
	for _, r := range recRunner.reqs {
		if r.AgentHandle == "sora-qa" || r.AgentHandle == "kira-security" {
			recRunner.mu.Unlock()
			t.Fatalf("CRITICAL: QA reviewer %q was dispatched despite failing Pre-QA gate!", r.AgentHandle)
		}
	}
	recRunner.mu.Unlock()

	updatedIss, err := st.GetIssue(ctx, proj.ID, iss.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedIss.Status != domain.StatusInProgress || updatedIss.ReviewRounds != 1 {
		t.Fatalf("expected issue bounced to in_progress with review_rounds=1, got status=%s rounds=%d", updatedIss.Status, updatedIss.ReviewRounds)
	}

	// Wait briefly for the instant rework run to settle, then switch TestCommand to PASS.
	time.Sleep(80 * time.Millisecond)
	passCmd := "echo 'PASS ok' && exit 0"
	if _, err := svc.UpdateProject(ctx, proj.Key, service.UpdateProjectInput{TestCommand: &passCmd}); err != nil {
		t.Fatal(err)
	}

	// Submit for review again -> Pre-QA Gate passes and dispatches QA Reviewer with PASSED note!
	if _, err := svc.UpdateIssue(ctx, proj.Key, iss.Key, u.ID, service.UpdateIssueInput{Status: &inRev}); err != nil {
		t.Fatal(err)
	}
	qaReq := recRunner.waitReq(t, func(r runner.RunRequest) bool {
		return (r.AgentHandle == "sora-qa" || r.AgentHandle == "kira-security") &&
			strings.Contains(r.Prompt, "Pre-QA Verification Gate PASSED")
	})
	if qaReq.IssueKey != iss.Key {
		t.Fatalf("unexpected QA request after passing Pre-QA gate: %+v", qaReq)
	}
}

func TestRefineIssueSpecDispatchesLeadArchitectAndUpdatesSpecOnly(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "refine.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	bus := events.NewBus()
	key, _ := secret.DeriveKey("refine-key")
	svc := service.New(st, bus, key)
	u, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{
		Key:               "REF",
		Name:              "Refine Test",
		RootDir:           t.TempDir(),
		SeedStarterAgents: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	iss, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		Title:  "Add webhook signature verification",
		Status: domain.StatusTodo,
	})
	if err != nil {
		t.Fatal(err)
	}

	recRunner := newRecordingRunner()
	mgr := runner.NewManager(st, bus, recRunner)
	orch := New(st, bus, mgr, recRunner, "http://127.0.0.1:8080")

	agentName, err := orch.RefineIssueSpec(ctx, proj.Key, iss.Key)
	if err != nil || !strings.Contains(agentName, "Aria") {
		t.Fatalf("RefineIssueSpec: agent=%q err=%v", agentName, err)
	}
	req := recRunner.waitReq(t, func(r runner.RunRequest) bool {
		return r.AgentHandle == "aria-lead" && strings.Contains(r.Prompt, "cadence_refine_issue")
	})
	if !strings.Contains(req.Prompt, "DO NOT modify repository source files") {
		t.Fatalf("expected read-only instruction in refine prompt, got %s", req.Prompt)
	}

	// Verify RefineIssueSpecFields enriches description/AC/points without changing status.
	refined, err := svc.RefineIssueSpecFields(ctx, proj.Key, iss.Key,
		"Verify HMAC-SHA256 headers in internal/notify/webhook.go.",
		[]string{"Reject missing signatures", "Use hmac.Equal constant-time check", "Add unit tests"},
		3, domain.DisciplineSecurity,
	)
	if err != nil {
		t.Fatalf("RefineIssueSpecFields: %v", err)
	}
	if refined.Status != domain.StatusTodo || len(refined.AcceptanceCriteria) != 3 || refined.StoryPoints != 3 || refined.Discipline != domain.DisciplineSecurity {
		t.Fatalf("unexpected refined issue: %+v", refined)
	}
}
