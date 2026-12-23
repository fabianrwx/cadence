package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/service"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
)

func TestMCPAuthLifecycleGuardsAndConfigReconcile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()

	// Create real git repo to exercise non-empty handoff guard via MCP!
	repoDir := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := vcs.RunGit(ctx, repoDir, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("init\n"), 0o644)
	_, _ = vcs.RunGit(ctx, repoDir, "add", ".")
	_, _ = vcs.RunGit(ctx, repoDir, "commit", "-m", "initial")

	st, err := store.Open(ctx, filepath.Join(tmp, "cadence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	key, _ := secret.DeriveKey("mcp-test")
	svc := service.New(st, events.NewBus(), key)
	u, _ := svc.EnsureLocalUser(ctx)

	proj, err := svc.CreateProject(ctx, service.CreateProjectInput{
		Key:               "MCP",
		Name:              "MCP Test",
		RootDir:           repoDir,
		AutonomyMode:      domain.AutonomyRiskGated,
		SeedStarterAgents: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tok, err := svc.RotateProjectAPIToken(ctx, proj.Key)
	if err != nil {
		t.Fatal(err)
	}
	iss, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		Title:  "Test MCP workflow",
		Status: domain.StatusTodo,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Create empty story branch matching issue.
	_, _ = vcs.RunGit(ctx, repoDir, "branch", iss.BranchName, "main")

	srv := NewServer(svc)

	// 1. Missing/invalid token rejected with 401.
	reqBad := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	recBad := httptest.NewRecorder()
	srv.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", recBad.Code)
	}

	callTool := func(name string, args map[string]any) (string, bool) {
		payload, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params":  map[string]any{"name": name, "arguments": args},
		})
		req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP %s failed: %d %s", name, rec.Code, rec.Body.String())
		}
		var resp struct {
			Result struct {
				Content []struct{ Text string } `json:"content"`
				IsError bool                    `json:"isError"`
			} `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		return resp.Result.Content[0].Text, resp.Result.IsError
	}

	// 2. Developer claims issue.
	if out, isErr := callTool("cadence_claim_issue", map[string]any{"issue_key": iss.Key, "agent_handle": "marcus-backend"}); isErr {
		t.Fatalf("claim failed: %s", out)
	}

	// 3. Empty branch handoff MUST be rejected!
	if out, isErr := callTool("cadence_submit_for_review", map[string]any{"issue_key": iss.Key, "agent_handle": "marcus-backend", "summary": "done"}); !isErr || !strings.Contains(out, "no commits") {
		t.Fatalf("expected empty branch rejection, got isErr=%v out=%s", isErr, out)
	}

	// Commit real work on branch, then submit succeeds!
	_, _ = vcs.RunGit(ctx, repoDir, "checkout", iss.BranchName)
	_ = os.WriteFile(filepath.Join(repoDir, "feature.txt"), []byte("real work\n"), 0o644)
	_, _ = vcs.RunGit(ctx, repoDir, "add", ".")
	_, _ = vcs.RunGit(ctx, repoDir, "commit", "-m", "implement feature")
	_, _ = vcs.RunGit(ctx, repoDir, "checkout", "main")

	if out, isErr := callTool("cadence_submit_for_review", map[string]any{"issue_key": iss.Key, "agent_handle": "marcus-backend", "summary": "real commit"}); isErr {
		t.Fatalf("submit after commit failed: %s", out)
	}

	// 4. Developer cannot self-approve!
	if out, isErr := callTool("cadence_submit_qa_verdict", map[string]any{"issue_key": iss.Key, "reviewer_handle": "marcus-backend", "verdict": "PASS"}); !isErr {
		t.Fatalf("expected developer self-approval rejection, got %s", out)
	}

	// 5. Independent QA reviewer PASS moves to approved + queued (NOT done — Approval != Completion!).
	if out, isErr := callTool("cadence_submit_qa_verdict", map[string]any{"issue_key": iss.Key, "reviewer_handle": "sora-qa", "verdict": "PASS", "feedback": "Verified."}); isErr {
		t.Fatalf("QA PASS failed: %s", out)
	}
	after, _ := st.GetIssue(ctx, proj.ID, iss.ID)
	if after.Status != domain.StatusApproved || after.MergeState != domain.MergeQueued {
		t.Fatalf("expected approved+queued (not done!), got status=%s merge_state=%s", after.Status, after.MergeState)
	}

	// 6. .mcp.json reconciler preserves foreign entries and writes 0600.
	_ = os.WriteFile(filepath.Join(repoDir, ".mcp.json"), []byte(`{"customFlag":true,"mcpServers":{"postgres":{"command":"pg-mcp"}}}`), 0o600)
	if err := ReconcileProjectMCPConfig(ctx, repoDir, "http://127.0.0.1:8080", tok); err != nil {
		t.Fatalf("ReconcileProjectMCPConfig: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(repoDir, ".mcp.json"))
	if !strings.Contains(string(raw), `"postgres"`) || !strings.Contains(string(raw), `"customFlag"`) || !strings.Contains(string(raw), `"cadence"`) {
		t.Fatalf("expected foreign server and top-level key preserved: %s", raw)
	}

	// 7. cadence_create_issue supports acceptance_criteria and resolves epic_id by epic key (EP-1).
	ep, err := svc.CreateEpic(ctx, proj.Key, "", service.CreateEpicInput{Title: "Auth Epic", Description: "Build auth"})
	if err != nil {
		t.Fatalf("CreateEpic: %v", err)
	}
	createOut, isErr := callTool("cadence_create_issue", map[string]any{
		"title":               "Add JWT login",
		"epic_id":             ep.Key,
		"discipline":          "backend",
		"story_points":        3,
		"acceptance_criteria": []string{"Returns 200 on valid login", "Rejects expired tokens"},
	})
	if isErr {
		t.Fatalf("cadence_create_issue with epic_key + acceptance_criteria failed: %s", createOut)
	}
	allIssues, err := st.ListIssues(ctx, proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, it := range allIssues {
		if it.Title == "Add JWT login" {
			found = true
			if it.EpicID != ep.ID {
				t.Fatalf("expected epic key %s resolved to %s, got %s", ep.Key, ep.ID, it.EpicID)
			}
			if len(it.AcceptanceCriteria) != 2 || it.AcceptanceCriteria[0].Text != "Returns 200 on valid login" {
				t.Fatalf("expected 2 acceptance criteria preserved, got %+v", it.AcceptanceCriteria)
			}
		}
	}
	if !found {
		t.Fatal("created issue not found")
	}

	// 8. QA verdict updates acceptance criteria: partial check on CHANGES_REQUESTED, auto-check-all on PASS.
	acIss, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		Title:  "QA AC check",
		Status: domain.StatusInReview,
		AcceptanceCriteria: []store.AcceptanceCriterion{
			{ID: "ac-1", Text: "Endpoint returns 200"},
			{ID: "ac-2", Text: "Rejects unauthorized"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Partial verification on CHANGES_REQUESTED checks ac-1 and leaves ac-2 unchecked.
	if out, isErr := callTool("cadence_submit_qa_verdict", map[string]any{
		"issue_key":         acIss.Key,
		"reviewer_handle":   "sora-qa",
		"verdict":           "CHANGES_REQUESTED",
		"feedback":          "Missing 401 check on unauthorized requests",
		"verified_criteria": []string{"ac-1"},
	}); isErr {
		t.Fatalf("CHANGES_REQUESTED with verified_criteria failed: %s", out)
	}
	mid, err := st.GetIssue(ctx, proj.ID, acIss.ID)
	if err != nil || !mid.AcceptanceCriteria[0].Done || mid.AcceptanceCriteria[1].Done {
		t.Fatalf("expected ac-1 done & ac-2 pending after partial QA rejection, got %+v err=%v", mid.AcceptanceCriteria, err)
	}
	// Move back to in_review and submit PASS -> all acceptance criteria checked off automatically.
	mid.Status = domain.StatusInReview
	if _, err := st.UpdateIssue(ctx, mid, domain.StatusInProgress); err != nil {
		t.Fatal(err)
	}
	if out, isErr := callTool("cadence_submit_qa_verdict", map[string]any{
		"issue_key":       acIss.Key,
		"reviewer_handle": "sora-qa",
		"verdict":         "PASS",
		"feedback":        "All criteria verified.",
	}); isErr {
		t.Fatalf("PASS failed: %s", out)
	}
	passed, err := st.GetIssue(ctx, proj.ID, acIss.ID)
	if err != nil || !passed.AcceptanceCriteria[0].Done || !passed.AcceptanceCriteria[1].Done {
		t.Fatalf("expected all acceptance criteria checked on PASS, got %+v err=%v", passed.AcceptanceCriteria, err)
	}

	// 9. QA reviewer CAN claim & submit their own assigned QA story, CANNOT submit
	//    another agent's story, CANNOT self-approve, and Lead CAN approve it.
	qaAgent, err := st.GetAgentByHandle(ctx, proj.ID, "sora-qa")
	if err != nil {
		t.Fatal(err)
	}
	qaTask, err := svc.CreateIssue(ctx, proj.Key, u.ID, service.CreateIssueInput{
		Title:           "E2E OpenLDAP verification",
		Discipline:      domain.DisciplineQA,
		Status:          domain.StatusTodo,
		AssignedAgentID: qaAgent.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Create a real commit on qaTask's branch so non-empty handoff guard passes.
	_, _ = vcs.RunGit(ctx, repoDir, "checkout", "-b", qaTask.BranchName, "main")
	_ = os.WriteFile(filepath.Join(repoDir, "qa-report.md"), []byte("# QA Passed\n"), 0o644)
	_, _ = vcs.RunGit(ctx, repoDir, "add", "qa-report.md")
	_, _ = vcs.RunGit(ctx, repoDir, "commit", "-m", "add qa report")
	_, _ = vcs.RunGit(ctx, repoDir, "checkout", "main")

	if out, isErr := callTool("cadence_claim_issue", map[string]any{"issue_key": qaTask.Key, "agent_handle": "sora-qa"}); isErr {
		t.Fatalf("expected reviewer to claim own QA story: %s", out)
	}
	if out, isErr := callTool("cadence_submit_for_review", map[string]any{"issue_key": qaTask.Key, "agent_handle": "sora-qa", "summary": "All E2E checks green"}); isErr {
		t.Fatalf("expected reviewer to submit own QA story for review: %s", out)
	}
	// Reviewer still CANNOT self-approve their own assigned QA story!
	if _, isErr := callTool("cadence_submit_qa_verdict", map[string]any{"issue_key": qaTask.Key, "reviewer_handle": "sora-qa", "verdict": "PASS"}); !isErr {
		t.Fatal("CRITICAL: reviewer must not be allowed to self-approve their own QA story")
	}
	// Independent Lead Architect CAN approve QA's submitted story!
	if out, isErr := callTool("cadence_submit_qa_verdict", map[string]any{"issue_key": qaTask.Key, "reviewer_handle": "aria-lead", "verdict": "PASS", "feedback": "E2E report verified."}); isErr {
		t.Fatalf("expected Lead Architect to approve QA story: %s", out)
	}
}
