package orchestrator

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/runner"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
)

type recordingRunner struct {
	mu   sync.Mutex
	reqs []runner.RunRequest
	ch   chan runner.RunRequest
}

func newRecordingRunner() *recordingRunner {
	return &recordingRunner{ch: make(chan runner.RunRequest, 32)}
}

func (r *recordingRunner) Start(_ context.Context, req runner.RunRequest) (runner.RunHandle, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	r.ch <- req
	return &instantHandle{sessionID: "sess-" + req.AgentHandle}, nil
}

func (r *recordingRunner) waitReq(t *testing.T, match func(runner.RunRequest) bool) runner.RunRequest {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case req := <-r.ch:
			if match(req) {
				return req
			}
		case <-deadline:
			r.mu.Lock()
			got := append([]runner.RunRequest(nil), r.reqs...)
			r.mu.Unlock()
			t.Fatalf("timed out waiting for expected run dispatch; saw %d requests: %+v", len(got), got)
		}
	}
}

type instantHandle struct {
	sessionID string
}

func (h *instantHandle) Events() <-chan runner.StreamEvent {
	ch := make(chan runner.StreamEvent, 1)
	ch <- runner.StreamEvent{Kind: "status", Text: "ok", SessionID: h.sessionID}
	close(ch)
	return ch
}
func (h *instantHandle) Wait() runner.RunResult {
	return runner.RunResult{ExitCode: 0, SessionID: h.sessionID, TokensIn: 100, TokensOut: 50, CostUSD: 0.01}
}
func (h *instantHandle) Cancel() error { return nil }

func TestAutonomousSDLCLoopsRecoveryAndEpicDecompose(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "orch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	bus := events.NewBus()
	key, _ := secret.DeriveKey("orch-test")
	svc := service.New(st, bus, key)
	u, _ := svc.EnsureLocalUser(ctx)

	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{
		Key:               "AUT",
		Name:              "Autonomous Test",
		AutonomyMode:      domain.AutonomyFullAuto,
		SeedStarterAgents: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	agents, _ := st.ListAgents(ctx, proj.ID)
	var marcus store.Agent
	for _, a := range agents {
		if a.Handle == "marcus-backend" {
			marcus = a
		}
		if a.Role == domain.RoleReviewer {
			a.SystemPrompt = "CUSTOM_QA_POLICY: verify GET /api/stats"
			_, _ = st.UpdateAgent(ctx, a)
		}
	}

	ep, err := svc.CreateEpic(ctx, proj.Key, u.ID, service.CreateEpicInput{
		Title:       "Autonomous Billing",
		Description: "Add metered usage billing and alerts",
	})
	if err != nil {
		t.Fatal(err)
	}
	i1, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		EpicID:          ep.ID,
		Title:           "Build usage ledger",
		Discipline:      domain.DisciplineBackend,
		Status:          domain.StatusInProgress,
		Ready:           true,
		AssignedAgentID: marcus.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	i2, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		EpicID:     ep.ID,
		Title:      "Add billing webhook",
		Discipline: domain.DisciplineBackend,
		Status:     domain.StatusTodo,
		Ready:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddIssueDependency(ctx, proj.Key, i2.Key, i1.Key, "blocks"); err != nil {
		t.Fatal(err)
	}

	// Seed a stranded 'running' run to verify boot crash recovery!
	stranded, err := st.CreateAgentRun(ctx, store.AgentRun{
		ID:        uuid.NewString(),
		ProjectID: proj.ID,
		IssueID:   i1.ID,
		AgentID:   marcus.ID,
		Kind:      "implement",
		Status:    "running",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Seed 5 high-friction outcomes for backend+schema+ui so DecomposeEpic receives friction warning!
	for k := 0; k < 5; k++ {
		dummy, _ := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{Title: "hist", Status: domain.StatusDone})
		_ = st.RecordStoryOutcome(ctx, store.StoryOutcome{
			ID: uuid.NewString(), ProjectID: proj.ID, IssueID: dummy.ID,
			AgentProvider: "claude", Discipline: "backend", ShapeKey: "backend+schema+ui",
			TerminalStatus: "done", FirstPassClean: k == 0, ReviewRounds: 2,
		})
	}

	rec := newRecordingRunner()
	runMgr := runner.NewManager(st, bus, rec)
	orch := New(st, bus, runMgr, rec, "http://127.0.0.1:8080")
	orch.Start(ctx)

	// 1. Verify boot crash recovery marked stranded run failed.
	runsAfterBoot, _ := st.ListRunsByIssue(ctx, i1.ID)
	foundRecovered := false
	for _, r := range runsAfterBoot {
		if r.ID == stranded.ID && r.Status == "failed" && strings.Contains(r.ErrorSummary, "restart") {
			foundRecovered = true
		}
	}
	if !foundRecovered {
		t.Fatalf("expected stranded run %s recovered to failed, got %+v", stranded.ID, runsAfterBoot)
	}

	// 2. Verify @Agent comment directive launches live run automatically (reusing queued run ID, no duplicates!).
	cmtRes, err := svc.AddComment(ctx, proj.Key, i1.Key, u.ID, service.AddCommentInput{
		Body: "@marcus-backend please add idempotency check",
	})
	if err != nil {
		t.Fatal(err)
	}
	dirReq := rec.waitReq(t, func(r runner.RunRequest) bool {
		return r.IssueKey == i1.Key && r.AgentHandle == "marcus-backend" && strings.Contains(r.Prompt, "idempotency check")
	})
	if dirReq.RunID != cmtRes.QueuedRuns[0].ID {
		t.Fatalf("expected directive dispatch to reuse queued run ID %s, got %s", cmtRes.QueuedRuns[0].ID, dirReq.RunID)
	}

	// Wait briefly for instantHandle to complete so issue slot frees cleanly.
	time.Sleep(50 * time.Millisecond)

	// 3. Verify submitting for review auto-dispatches independent QA Reviewer (NOT marcus-backend!).
	if _, err := svc.SubmitForReview(ctx, proj.Key, i1.Key, "marcus-backend", "implemented"); err != nil {
		t.Fatal(err)
	}
	qaReq := rec.waitReq(t, func(r runner.RunRequest) bool {
		return r.IssueKey == i1.Key && r.AgentHandle != "marcus-backend" && strings.Contains(r.Prompt, "cadence_submit_qa_verdict")
	})
	if qaReq.AgentHandle == "marcus-backend" {
		t.Fatal("implementer must never be auto-dispatched as QA reviewer")
	}
	if !strings.Contains(qaReq.Prompt, "CUSTOM_QA_POLICY: verify GET /api/stats") {
		t.Fatalf("expected QA reviewer SystemPrompt to be included in review prompt, got: %s", qaReq.Prompt)
	}

	time.Sleep(50 * time.Millisecond)

	// 4. Verify QA CHANGES_REQUESTED auto-resumes developer with feedback AND records a qa_rejection memory!
	if _, err := svc.SubmitQAVerdict(ctx, proj.Key, i1.Key, qaReq.AgentHandle, "CHANGES_REQUESTED", "Add nil guard in Store.Record"); err != nil {
		t.Fatal(err)
	}
	reworkReq := rec.waitReq(t, func(r runner.RunRequest) bool {
		return r.IssueKey == i1.Key && r.AgentHandle == "marcus-backend" && strings.Contains(r.Prompt, "Add nil guard in Store.Record")
	})
	if reworkReq.ResumeID == "" {
		t.Fatal("expected rework dispatch to pass --resume session ID from prior run")
	}
	if !strings.Contains(reworkReq.Prompt, "Repository Lessons to Apply:") {
		t.Fatalf("expected rework prompt to include freshly recorded qa_rejection memory, got: %s", reworkReq.Prompt)
	}
	mems, _ := st.ListEffectiveMemories(ctx, proj.ID, 10)
	if len(mems) == 0 || mems[0].SourceKind != "qa_rejection" {
		t.Fatalf("expected automatic qa_rejection memory recorded, got %+v", mems)
	}

	time.Sleep(50 * time.Millisecond)

	// 5. Verify marking AUT-1 done under full_auto automatically unblocks, assigns, and dispatches AUT-2!
	doneSt := domain.StatusDone
	if _, err := svc.UpdateIssue(ctx, proj.Key, i1.Key, u.ID, service.UpdateIssueInput{Status: &doneSt}); err != nil {
		t.Fatal(err)
	}
	unblockedReq := rec.waitReq(t, func(r runner.RunRequest) bool {
		return r.IssueKey == i2.Key
	})
	if unblockedReq.IssueKey != i2.Key {
		t.Fatalf("expected unblocked issue %s dispatched", i2.Key)
	}

	// 6. Verify DecomposeEpic briefs Lead Architect with ShapeDigest friction warning!
	leadName, err := orch.DecomposeEpic(ctx, proj.Key, ep.ID)
	if err != nil || leadName == "" {
		t.Fatalf("DecomposeEpic: %q err=%v", leadName, err)
	}
	decReq := rec.waitReq(t, func(r runner.RunRequest) bool {
		return strings.Contains(r.Prompt, "Decompose Epic "+ep.Key)
	})
	if !strings.Contains(decReq.Prompt, "backend+schema+ui") {
		t.Fatalf("expected ShapeDigest friction warning in Lead prompt, got: %s", decReq.Prompt)
	}
}
