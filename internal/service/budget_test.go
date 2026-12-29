package service

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/store"
)

func TestIssueBudgetUpdateValidationHistoryAndClearNeedsHuman(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := newTestService(t)

	u, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:                   "BUD",
		Name:                  "Budget Test",
		BudgetLimitUSD:        50.0,
		DefaultIssueBudgetUSD: 5.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	iss, err := svc.CreateIssue(ctx, proj.Key, u.ID, CreateIssueInput{
		Title:  "Story hitting budget cap",
		Status: domain.StatusInReview,
	})
	if err != nil {
		t.Fatal(err)
	}
	if iss.BudgetUSD != 5.0 {
		t.Fatalf("expected default budget 5.0, got %.2f", iss.BudgetUSD)
	}

	// Reject invalid story budgets (0, negative, NaN, Inf).
	for _, bad := range []float64{0, -10, math.NaN(), math.Inf(1)} {
		b := bad
		if _, err := svc.UpdateIssue(ctx, proj.Key, iss.Key, u.ID, UpdateIssueInput{BudgetUSD: &b}); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for budget %v, got %v", bad, err)
		}
	}

	// Simulate story hitting its $5.00 cap and being flagged NeedsHuman.
	iss.CostUSD = 5.10
	iss.NeedsHuman = true
	iss.HumanReason = "Budget circuit breaker tripped ($5.10 / $5.00)"
	if _, err := svc.Store().UpdateIssue(ctx, iss, ""); err != nil {
		t.Fatal(err)
	}

	// Raising budget to $5.05 (still <= spend $5.10) must NOT clear NeedsHuman.
	stillLow := 5.05
	updated, err := svc.UpdateIssue(ctx, proj.Key, iss.Key, u.ID, UpdateIssueInput{BudgetUSD: &stillLow})
	if err != nil {
		t.Fatalf("UpdateIssue stillLow: %v", err)
	}
	if !updated.NeedsHuman {
		t.Fatalf("expected NeedsHuman to remain true when new budget %.2f <= cost %.2f", updated.BudgetUSD, updated.CostUSD)
	}

	// Raising budget to $25.00 (> spend $5.10) must persist, record history, and clear budget NeedsHuman.
	raised := 25.0
	updated, err = svc.UpdateIssue(ctx, proj.Key, iss.Key, u.ID, UpdateIssueInput{BudgetUSD: &raised})
	if err != nil {
		t.Fatalf("UpdateIssue raised: %v", err)
	}
	if updated.BudgetUSD != 25.0 {
		t.Fatalf("expected budget_usd 25.0, got %.2f", updated.BudgetUSD)
	}
	if updated.NeedsHuman || updated.HumanReason != "" {
		t.Fatalf("expected stale budget NeedsHuman to be cleared, got needs_human=%v reason=%q", updated.NeedsHuman, updated.HumanReason)
	}

	hist, err := svc.Store().ListHistory(ctx, iss.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range hist {
		if h.Field == "budget_usd" && h.OldValue == "$5.05" && h.NewValue == "$25.00" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected budget_usd history entry $5.05 -> $25.00, got %+v", hist)
	}

	// Non-budget NeedsHuman reason must NOT be auto-cleared when raising budget.
	nonBudget := updated
	nonBudget.NeedsHuman = true
	nonBudget.HumanReason = "QA found a security regression"
	if _, err := svc.Store().UpdateIssue(ctx, nonBudget, ""); err != nil {
		t.Fatal(err)
	}
	higher := 40.0
	updated, err = svc.UpdateIssue(ctx, proj.Key, iss.Key, u.ID, UpdateIssueInput{BudgetUSD: &higher})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.NeedsHuman || updated.HumanReason != "QA found a security regression" {
		t.Fatalf("expected non-budget NeedsHuman to be preserved, got needs_human=%v reason=%q", updated.NeedsHuman, updated.HumanReason)
	}
}

func TestProjectUpdateApplyIssueBudgetToOpenIssues(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := newTestService(t)

	u, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:                   "PRJ",
		Name:                  "Bulk Budget Project",
		BudgetLimitUSD:        50.0,
		DefaultIssueBudgetUSD: 5.0,
	})
	if err != nil {
		t.Fatal(err)
	}

	openCapped, err := svc.CreateIssue(ctx, proj.Key, u.ID, CreateIssueInput{Title: "Open capped story", Status: domain.StatusInReview})
	if err != nil {
		t.Fatal(err)
	}
	openCapped.CostUSD = 5.25
	openCapped.NeedsHuman = true
	openCapped.HumanReason = "budget cap reached: issue PRJ-1 spent $5.25 / $5.00"
	if _, err := svc.Store().UpdateIssue(ctx, openCapped, ""); err != nil {
		t.Fatal(err)
	}

	openOtherFlag, err := svc.CreateIssue(ctx, proj.Key, u.ID, CreateIssueInput{Title: "Open non-budget flagged", Status: domain.StatusInProgress})
	if err != nil {
		t.Fatal(err)
	}
	openOtherFlag.NeedsHuman = true
	openOtherFlag.HumanReason = "Awaiting product decision"
	if _, err := svc.Store().UpdateIssue(ctx, openOtherFlag, ""); err != nil {
		t.Fatal(err)
	}

	doneStory, err := svc.CreateIssue(ctx, proj.Key, u.ID, CreateIssueInput{Title: "Already done story", Status: domain.StatusDone})
	if err != nil {
		t.Fatal(err)
	}

	// Reject invalid project budgets.
	badVal := 0.0
	if _, err := svc.UpdateProject(ctx, proj.Key, UpdateProjectInput{BudgetLimitUSD: &badVal}); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for budget_limit_usd=0, got %v", err)
	}
	if _, err := svc.UpdateProject(ctx, proj.Key, UpdateProjectInput{DefaultIssueBudgetUSD: &badVal}); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for default_issue_budget_usd=0, got %v", err)
	}

	// Without apply_issue_budget_to_open, existing open stories keep their $5.00 cap.
	newLimit := 200.0
	newDefault := 20.0
	applyFalse := false
	if _, err := svc.UpdateProject(ctx, proj.Key, UpdateProjectInput{
		BudgetLimitUSD:         &newLimit,
		DefaultIssueBudgetUSD:  &newDefault,
		ApplyIssueBudgetToOpen: &applyFalse,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Store().GetIssue(ctx, proj.ID, openCapped.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.BudgetUSD != 5.0 {
		t.Fatalf("expected existing open story to remain $5.00 when apply_issue_budget_to_open=false, got %.2f", got.BudgetUSD)
	}

	// With apply_issue_budget_to_open=true, open stories get $100.00, budget NeedsHuman clears,
	// non-budget NeedsHuman stays, done stories stay at $5.00, and SSE issue.updated fires.
	ch, unsub := svc.Bus().Subscribe(proj.ID)
	defer unsub()

	hundred := 100.0
	applyTrue := true
	if _, err := svc.UpdateProject(ctx, proj.Key, UpdateProjectInput{
		BudgetLimitUSD:         &hundred,
		DefaultIssueBudgetUSD:  &hundred,
		ApplyIssueBudgetToOpen: &applyTrue,
	}); err != nil {
		t.Fatal(err)
	}

	gotCapped, err := svc.Store().GetIssue(ctx, proj.ID, openCapped.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotCapped.BudgetUSD != 100.0 {
		t.Fatalf("expected openCapped budget $100.00, got %.2f", gotCapped.BudgetUSD)
	}
	if gotCapped.NeedsHuman || gotCapped.HumanReason != "" {
		t.Fatalf("expected budget NeedsHuman cleared on bulk apply, got %v %q", gotCapped.NeedsHuman, gotCapped.HumanReason)
	}

	gotOther, err := svc.Store().GetIssue(ctx, proj.ID, openOtherFlag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotOther.BudgetUSD != 100.0 {
		t.Fatalf("expected openOtherFlag budget $100.00, got %.2f", gotOther.BudgetUSD)
	}
	if !gotOther.NeedsHuman || gotOther.HumanReason != "Awaiting product decision" {
		t.Fatalf("expected non-budget NeedsHuman preserved, got %v %q", gotOther.NeedsHuman, gotOther.HumanReason)
	}

	gotDone, err := svc.Store().GetIssue(ctx, proj.ID, doneStory.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotDone.BudgetUSD != 5.0 {
		t.Fatalf("expected done story budget to remain untouched ($5.00), got %.2f", gotDone.BudgetUSD)
	}

	// Verify issue.updated SSE events were published for the two open stories.
	seenIssues := map[string]bool{}
	deadline := time.After(time.Second)
	for len(seenIssues) < 2 {
		select {
		case ev := <-ch:
			if ev.Type == "issue.updated" {
				if iss, ok := ev.Payload.(store.Issue); ok {
					seenIssues[iss.ID] = true
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for issue.updated events, got %v", seenIssues)
		}
	}
	if !seenIssues[openCapped.ID] || !seenIssues[openOtherFlag.ID] {
		t.Fatalf("missing expected issue.updated events: %v", seenIssues)
	}
}

func TestBudgetUpdatesConcurrentRaceSafety(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := newTestService(t)

	u, err := svc.EnsureLocalUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := svc.CreateProject(ctx, CreateProjectInput{
		Key:                   "RACE",
		Name:                  "Race Budget",
		BudgetLimitUSD:        500.0,
		DefaultIssueBudgetUSD: 10.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	iss, err := svc.CreateIssue(ctx, proj.Key, u.ID, CreateIssueInput{
		Title:  "Concurrent budget target",
		Status: domain.StatusTodo,
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(2)
		val := float64(20 + i*5)
		go func(v float64) {
			defer wg.Done()
			_, _ = svc.UpdateIssue(ctx, proj.Key, iss.Key, u.ID, UpdateIssueInput{BudgetUSD: &v})
		}(val)
		go func(v float64) {
			defer wg.Done()
			apply := true
			_, _ = svc.UpdateProject(ctx, proj.Key, UpdateProjectInput{
				DefaultIssueBudgetUSD:  &v,
				ApplyIssueBudgetToOpen: &apply,
			})
		}(val + 1)
	}
	wg.Wait()

	finalIss, err := svc.Store().GetIssue(ctx, proj.ID, iss.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finalIss.BudgetUSD < 20 {
		t.Fatalf("expected updated budget >= 20, got %.2f", finalIss.BudgetUSD)
	}
}
