package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/store"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "cadence.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	key, err := secret.DeriveKey("test-master-secret")
	if err != nil {
		t.Fatal(err)
	}
	return New(st, events.NewBus(), key)
}

func TestJiraWorkflowCrossProjectDepsAndAgentDirecting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := newTestService(t)

	user, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatalf("EnsureLocalUser: %v", err)
	}

	projA, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:               "CORE",
		Name:              "Core Platform",
		AutonomyMode:      domain.AutonomyRiskGated,
		SeedStarterAgents: true,
	})
	if err != nil {
		t.Fatalf("CreateProject A: %v", err)
	}
	projB, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:  "PAY",
		Name: "Payments",
	})
	if err != nil {
		t.Fatalf("CreateProject B: %v", err)
	}

	// Verify starter agents were seeded.
	agents, err := svc.Store().ListAgents(ctx, projA.ID)
	if err != nil || len(agents) < 4 {
		t.Fatalf("expected seeded starter agents, got %d err=%v", len(agents), err)
	}

	// Create Epic + 2 Issues.
	ep, err := svc.CreateEpic(ctx, projA.Key, user.ID, CreateEpicInput{Title: "Auth Overhaul"})
	if err != nil || ep.Key != "CORE-E1" {
		t.Fatalf("CreateEpic: %+v err=%v", ep, err)
	}
	i1, err := svc.CreateIssue(ctx, projA.Key, user.ID, CreateIssueInput{
		EpicID:    ep.ID,
		IssueType: domain.IssueTypeStory,
		Title:     "Add Argon2id login",
		Priority:  domain.PriorityHigh,
		Status:    domain.StatusTodo,
	})
	if err != nil || i1.Key != "CORE-1" {
		t.Fatalf("CreateIssue 1: %+v err=%v", i1, err)
	}
	i2, err := svc.CreateIssue(ctx, projA.Key, user.ID, CreateIssueInput{
		EpicID:    ep.ID,
		IssueType: domain.IssueTypeTask,
		Title:     "Wire session cookies",
		Status:    domain.StatusTodo,
	})
	if err != nil || i2.Key != "CORE-2" {
		t.Fatalf("CreateIssue 2: %+v err=%v", i2, err)
	}
	otherIssue, err := svc.CreateIssue(ctx, projB.Key, user.ID, CreateIssueInput{
		Title: "Stripe webhook",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Cross-project dependency MUST be rejected (fixing Shepherd v1 security hole).
	if _, err := svc.AddIssueDependency(ctx, projA.Key, i2.Key, otherIssue.ID, "blocks"); !errors.Is(err, ErrCrossProject) {
		t.Fatalf("expected ErrCrossProject, got %v", err)
	}

	// Valid dependency + cycle rejection.
	if _, err := svc.AddIssueDependency(ctx, projA.Key, i2.Key, i1.Key, "blocks"); err != nil {
		t.Fatalf("AddIssueDependency: %v", err)
	}
	if _, err := svc.AddIssueDependency(ctx, projA.Key, i1.Key, i2.Key, "blocks"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected cycle ErrValidation, got %v", err)
	}

	// DAG layout places CORE-1 in col 0 with downstream=1, CORE-2 in col 1.
	graph, err := svc.BuildProjectDAG(ctx, projA.ID, ep.ID)
	if err != nil || len(graph.Nodes) != 2 {
		t.Fatalf("BuildProjectDAG: %+v err=%v", graph, err)
	}
	if graph.Nodes[0].Column != 0 || graph.Nodes[0].DownstreamCount != 1 || graph.Nodes[1].Column != 1 {
		t.Fatalf("unexpected DAG layout: %+v", graph.Nodes)
	}

	// CAS status move + field history recording.
	inProg := domain.StatusInProgress
	wrongExpected := domain.StatusDone
	if _, err := svc.UpdateIssue(ctx, projA.Key, i1.Key, user.ID, UpdateIssueInput{
		Status:         &inProg,
		ExpectedStatus: &wrongExpected,
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected ErrConflict on mismatched CAS, got %v", err)
	}

	expectedTodo := domain.StatusTodo
	moved, err := svc.UpdateIssue(ctx, projA.Key, i1.Key, user.ID, UpdateIssueInput{
		Status:         &inProg,
		ExpectedStatus: &expectedTodo,
	})
	if err != nil || moved.Status != domain.StatusInProgress {
		t.Fatalf("UpdateIssue CAS failed: %+v err=%v", moved, err)
	}

	// @Agent comment directing queues a directive run and emits SSE event.
	ch, unsub := svc.Bus().Subscribe(projA.ID)
	defer unsub()
	res, err := svc.AddComment(ctx, projA.Key, i1.Key, user.ID, AddCommentInput{
		Body: "@marcus-backend please include constant-time hash comparison and unit tests",
	})
	if err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	if res.Comment.Kind != domain.CommentDirective || len(res.DirectedAgents) != 1 || len(res.QueuedRuns) != 1 {
		t.Fatalf("expected directive run for @marcus-backend, got %+v", res)
	}
	select {
	case ev := <-ch:
		if ev.Type != "run.queued" && ev.Type != "comment.created" {
			t.Fatalf("unexpected event type %q", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SSE event")
	}

	// Audit event with empty project_id (forged-token/global denial) MUST succeed (fixing Shepherd v1 FK drop).
	if err := svc.Store().RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ProjectID: "",
		ActorType: "unknown",
		Action:    "git_credential_serve",
		Result:    "denied",
		Reason:    "forged token",
	}); err != nil {
		t.Fatalf("global audit event failed FK check: %v", err)
	}
}
