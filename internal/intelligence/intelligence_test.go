package intelligence

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/store"
)

func TestFleetIntelligenceRankingAndRecurrencePruning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Build synthetic outcomes where claude/backend has 5/5 clean (100%) and gemini/backend has 2/5 clean (40%).
	var outcomes []store.StoryOutcome
	for i := 0; i < 5; i++ {
		outcomes = append(outcomes, store.StoryOutcome{
			ID: uuid.NewString(), AgentProvider: "claude", Discipline: "backend",
			ShapeKey: "backend", TerminalStatus: "done", FirstPassClean: true, CostUSD: 0.40,
		})
		outcomes = append(outcomes, store.StoryOutcome{
			ID: uuid.NewString(), AgentProvider: "gemini", Discipline: "backend",
			ShapeKey: "backend+schema+ui", TerminalStatus: "done", FirstPassClean: i < 2, ReviewRounds: 1, CostUSD: 0.30,
		})
	}

	rep := BuildReport(outcomes)
	if rep.TotalOutcomes != 10 || rep.FirstPassClean != 7 {
		t.Fatalf("unexpected totals: %+v", rep)
	}
	// Verify high-friction shape warning triggered on backend+schema+ui (40% clean, N=5).
	foundFriction := false
	for _, s := range rep.ByShape {
		if s.ShapeKey == "backend+schema+ui" && s.FrictionNote != "" {
			foundFriction = true
		}
	}
	if !foundFriction {
		t.Fatalf("expected friction warning for backend+schema+ui, got %+v", rep.ByShape)
	}

	// Learned ranking promotes claude over gemini when both have trusted samples.
	ranked := RankAgents([]store.Agent{
		{ID: "g", Provider: "gemini"},
		{ID: "c", Provider: "claude"},
	}, "backend", rep)
	if ranked[0].ID != "c" {
		t.Fatalf("expected claude ranked first, got %+v", ranked)
	}

	// Verify recurrence pruning supersedes old effective memory of same category.
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "intel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	proj, err := st.CreateProject(ctx, store.Project{ID: uuid.NewString(), Key: "INT", Slug: "int", Name: "Intel"})
	if err != nil {
		t.Fatal(err)
	}

	m1, err := RecordFailureLesson(ctx, st, proj.ID, "", "qa_rejection", "csrf", "api/", "403", "Always include SameSite check")
	if err != nil {
		t.Fatal(err)
	}
	m2, err := RecordFailureLesson(ctx, st, proj.ID, "", "merge_heal", "csrf", "api/", "403 again", "Verify Origin header AND Sec-Fetch-Site")
	if err != nil {
		t.Fatal(err)
	}
	effective, err := st.ListEffectiveMemories(ctx, proj.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(effective) != 1 || effective[0].ID != m2.ID || effective[0].ID == m1.ID {
		t.Fatalf("expected m1 superseded by m2, got %+v", effective)
	}
}
