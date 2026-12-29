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

func TestQADispatchBudgetCapSurfacesNeedsHumanAndComment(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "budget-qa.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	bus := events.NewBus()
	key, _ := secret.DeriveKey("budget-qa-key")
	svc := service.New(st, bus, key)
	u, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatal(err)
	}

	preQAOff := false
	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{
		Key:                   "QAB",
		Name:                  "QA Budget Cap",
		RootDir:               t.TempDir(),
		AutonomyMode:          domain.AutonomyRiskGated,
		BudgetLimitUSD:        100.0,
		DefaultIssueBudgetUSD: 5.0,
		SeedStarterAgents:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateProject(ctx, proj.Key, service.UpdateProjectInput{PreQAGateEnabled: &preQAOff}); err != nil {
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
		Title:           "Story at budget cap entering QA",
		Status:          domain.StatusInReview,
		AssignedAgentID: devID,
	})
	if err != nil {
		t.Fatal(err)
	}
	iss.CostUSD = 5.00
	if _, err := st.UpdateIssue(ctx, iss, ""); err != nil {
		t.Fatal(err)
	}

	runMgr := runner.NewManager(st, bus, nil)
	orch := New(st, bus, runMgr, nil, "http://127.0.0.1:0")

	ch, unsub := bus.Subscribe(proj.ID)
	defer unsub()

	orch.dispatchQAReviewer(ctx, proj, iss)

	got, err := st.GetIssue(ctx, proj.ID, iss.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.NeedsHuman {
		t.Fatalf("expected NeedsHuman=true after QA hit budget cap")
	}
	if !strings.Contains(strings.ToLower(got.HumanReason), "budget cap") {
		t.Fatalf("expected budget cap human_reason, got %q", got.HumanReason)
	}

	comments, err := st.ListComments(ctx, iss.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundComment := false
	for _, c := range comments {
		if c.Kind == domain.CommentEscalation && strings.Contains(c.Body, "QA Review paused") {
			foundComment = true
			break
		}
	}
	if !foundComment {
		t.Fatalf("expected Budget Circuit Breaker escalation comment, got %+v", comments)
	}

	sawAlert := false
	deadline := time.After(time.Second)
	for !sawAlert {
		select {
		case ev := <-ch:
			if ev.Type == "budget.alert" {
				sawAlert = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for budget.alert event")
		}
	}
}
