package dag

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestDAGCycleLayoutAndBottlenecks(t *testing.T) {
	t.Parallel()
	a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	edges := []Edge{
		{PrereqID: a, DependentID: b},
		{PrereqID: b, DependentID: c},
		{PrereqID: a, DependentID: d},
	}

	if err := ValidateNoCycle(a, a, edges); !errors.Is(err, ErrSelfDependency) {
		t.Fatalf("expected ErrSelfDependency, got %v", err)
	}
	if err := ValidateNoCycle(a, c, edges); !errors.Is(err, ErrCircularDependency) {
		t.Fatalf("expected ErrCircularDependency, got %v", err)
	}
	if err := ValidateNoCycle(d, c, edges); err != nil {
		t.Fatalf("expected valid edge, got %v", err)
	}

	pos := Layout([]uuid.UUID{a, b, c, d}, edges)
	if pos[a].Column != 0 || pos[b].Column != 1 || pos[c].Column != 2 || pos[d].Column != 1 {
		t.Fatalf("unexpected columns: %+v", pos)
	}

	counts := DownstreamCounts([]uuid.UUID{a, b, c, d}, edges)
	if counts[a] != 3 || counts[b] != 1 || counts[c] != 0 || counts[d] != 0 {
		t.Fatalf("unexpected downstream counts: %+v", counts)
	}
}
