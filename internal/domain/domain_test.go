package domain

import "testing"

func TestDisciplineWordBoundariesAndMentions(t *testing.T) {
	t.Parallel()

	// Regression test for Shepherd v1 bug: "specific" / "decision" must NOT match "ci" -> devops!
	if got := SuggestDiscipline("Make specific decision on billing", "Return exact API totals"); got == DisciplineDevOps {
		t.Fatalf("substring false positive: got %s for non-devops story", got)
	}
	if got := SuggestDiscipline("Add GitHub Actions CI pipeline", "Build container image"); got != DisciplineDevOps {
		t.Fatalf("expected devops, got %s", got)
	}
	if got := SuggestDiscipline("Add database migration for indexes", ""); got != DisciplineData {
		t.Fatalf("expected data, got %s", got)
	}

	mentions := ExtractMentions("@Backend-Claude please check this, cc @QA_Gemini and @backend-claude!")
	if len(mentions) != 2 || mentions[0] != "Backend-Claude" || mentions[1] != "QA_Gemini" {
		t.Fatalf("unexpected mentions: %#v", mentions)
	}

	if CanAgentTransition(RoleDeveloper, StatusInReview, StatusApproved) {
		t.Fatal("developer must never be allowed to approve")
	}
	if CanAgentTransition(RoleDeveloper, StatusApproved, StatusDone) {
		t.Fatal("developer must never be allowed to mark done")
	}
	if !CanAgentTransition(RoleReviewer, StatusInReview, StatusApproved) {
		t.Fatal("reviewer must be allowed to approve from in_review")
	}
}
